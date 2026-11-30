package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	mostHop   = 3                // how many plugins in a row may set each other off
	settle    = 10 * time.Second // how long after a plugin's tool call an event counts as set off by it
	guardWait = 30 * time.Second // how long a thinking plugin's own tool may take, such as a signal to another device
)

// never are the tools no plugin may use, since it runs while nobody watches:
// they could pay, unlock or change security settings, or change the plugins.
var never = []string{"write_plugin", "remove_plugin", "bluetooth_pair", "bluetooth_forget", "share_screen", "run_command", "run_shortcut"}

// limits are what one run of a plugin may do. A plugin that thinks carries
// them in its message, so the device whose model answers it checks them too.
type limits struct {
	Plugin  string   `json:"plugin"`
	Title   string   `json:"title"`
	Tools   []string `json:"tools"`
	Private []string `json:"private,omitempty"` // what the notice that set it off said, which never leaves this device
	Hop     int      `json:"hop"`               // how many plugins in a row set this run off
	Draft   string   `json:"draft,omitempty"`   // the notice whose reply its notify drafts, for xenon.ask
	Device  string   `json:"device,omitempty"`  // where the plugin lives, which a model on another device answers for
}

// limitsOf is what a run of plugin for t may do. What a notice said stays
// private, and so does what a signal carries from a run that was private.
func limitsOf(plugin Plugin, t trigger) limits {
	l := limits{Plugin: plugin.Name, Title: plugin.Title, Tools: plugin.Tools, Hop: t.Hop, Private: t.Private}
	if t.Event.fromNotice() {
		for _, field := range []string{"title", "text"} {
			if said := t.Event.text(field); said != "" {
				l.Private = append(l.Private, said)
			}
		}
	}
	return l
}

// check says why the run may not call tool with args, if it may not.
func (l limits) check(tool string, args map[string]any) error {
	used := tool
	if tool == "use_device" {
		used, _ = args["tool"].(string)
	}
	switch {
	case slices.Contains(never, used):
		return fmt.Errorf("A plugin never pays, unlocks or changes security settings, so %s can't use %s.", l.Title, used)
	case !slices.Contains(l.Tools, tool):
		return fmt.Errorf("%s isn't one of the tools %s may use.", tool, l.Title)
	case sendsAway(tool, args) && leaks(l.Private, args):
		return errors.New("A plugin sends only its own words to another device, never what a notice said.")
	}
	return nil
}

// sendsAway reports whether a call of tool with args reaches another device.
func sendsAway(tool string, args map[string]any) bool {
	device, _ := args["device"].(string)
	return tool == "use_device" || tool == "signal" && device != ""
}

// leaks reports whether args carry any of private, ignoring words too short
// to tell apart from the plugin's own.
func leaks(private []string, args map[string]any) bool {
	sent, _ := json.Marshal(args)
	return slices.ContainsFunc(private, func(said string) bool {
		quoted, _ := json.Marshal(strings.TrimSpace(said))
		bare := strings.Trim(string(quoted), `"`)
		return len(bare) >= 10 && strings.Contains(string(sent), bare)
	})
}

// The limits ride at the end of a thinking plugin's message, where JSON's
// escaped < keeps anything the event said from closing them early.
const (
	limitsOpen  = "<plugin-limits>"
	limitsClose = "</plugin-limits>"
)

func (l limits) tag() string {
	data, _ := json.Marshal(l)
	return limitsOpen + string(data) + limitsClose
}

// limitsIn reads the limits a message carries, if a plugin wrote it.
func limitsIn(said string) (limits, bool) {
	at := strings.LastIndex(said, limitsOpen)
	if at < 0 {
		return limits{}, false
	}
	data, _, closed := strings.Cut(said[at+len(limitsOpen):], limitsClose)
	var l limits
	if !closed || json.Unmarshal([]byte(data), &l) != nil {
		return limits{Title: "This plugin"}, true // unreadable limits allow nothing
	}
	return l, true
}

// Guard checks a tool call in a chat whose latest message is said: a turn a
// plugin started may make only the calls its plugin may, as intercept
// says.
func (p *Plugins) Guard(said, tool string, args map[string]any) (map[string]any, error) {
	l, ok := limitsIn(said)
	if !ok {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), guardWait)
	defer cancel()
	return p.intercept(ctx, l, tool, args)
}

// intercept checks a plugin's tool call against l, and answers in the
// tool's place the tools that act for the plugin itself: its notices,
// posted on its own device so their answers come back to it, and its
// signals, which carry its place in a chain. A nil answer lets the call
// reach the tool.
func (p *Plugins) intercept(ctx context.Context, l limits, tool string, args map[string]any) (map[string]any, error) {
	if err := l.check(tool, args); err != nil {
		return nil, err
	}
	p.chain.acted(l.Hop)
	p.used(l.Plugin, tool)
	switch tool {
	case "notify":
		if l.Draft != "" {
			return p.draftFor(l, args)
		}
		return p.notifyHome(ctx, l, args)
	case "signal":
		return map[string]any{}, p.signalFor(ctx, l, args)
	}
	return nil, nil
}

// notifyHome posts a thinking plugin's notice on the device it lives on,
// which may not be the one whose model answers it.
func (p *Plugins) notifyHome(ctx context.Context, l limits, args map[string]any) (map[string]any, error) {
	if p.isHere(l.Device) {
		return p.notifyFor(l.Plugin, args)
	}
	var posted map[string]any
	err := p.Call(ctx, l.Device, "POST", "/plugins/"+url.PathEscape(l.Plugin)+"/notices", args, &posted)
	return posted, err
}

// chain follows plugins setting each other off: an event heard within
// settle of a plugin's tool call counts as that plugin's doing.
// ponytail: any plugin's tool call counts, so two unrelated plugins close
// together can count as a chain.
type chain struct {
	mu      sync.Mutex
	lastAct time.Time // when a plugin last used a tool
	lastHop int       // and how many plugins in a row had set it off
}

// acted notes that a run hop plugins down a chain just used a tool.
func (c *chain) acted(hop int) {
	c.mu.Lock()
	c.lastHop, c.lastAct = hop, time.Now()
	c.mu.Unlock()
}

// hopNow is how many plugins in a row an event heard now follows.
func (c *chain) hopNow() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.lastAct) < settle {
		return c.lastHop + 1
	}
	return 0
}
