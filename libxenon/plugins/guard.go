package plugins

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	mostHop = 3                // how many plugins in a row may set each other off
	settle  = 10 * time.Second // how long after a plugin's tool call an event counts as set off by it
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
}

func limitsOf(plugin Plugin, e Event, hop int) limits {
	l := limits{Plugin: plugin.Name, Title: plugin.Title, Tools: plugin.Tools, Hop: hop}
	if e.kind() == "notice" {
		for _, field := range []string{"title", "text"} {
			if said, _ := e[field].(string); said != "" {
				l.Private = append(l.Private, said)
			}
		}
	}
	return l
}

// check says why the run may not call tool with args, if it may not.
func (l limits) check(tool string, args map[string]any) error {
	inner, _ := args["tool"].(string)
	switch {
	case slices.Contains(never, tool) || tool == "use_device" && slices.Contains(never, inner):
		return fmt.Errorf("A plugin never pays, unlocks or changes security settings, so %s can't use %s.", l.Title, cmp.Or(inner, tool))
	case !slices.Contains(l.Tools, tool):
		return fmt.Errorf("%s isn't one of the tools %s may use.", tool, l.Title)
	case (tool == "use_device" || tool == "signal" && args["device"] != nil && args["device"] != "") && leaks(l.Private, args):
		return errors.New("A plugin sends only its own words to another device, never what a notice said.")
	}
	return nil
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
// plugin started may make only the calls its plugin may. Its notices are
// posted here, with the answer that stands in for the tool's, so their
// answers come back to the plugin.
func (p *Plugins) Guard(said, tool string, args map[string]any) (map[string]any, error) {
	l, ok := limitsIn(said)
	if !ok {
		return nil, nil
	}
	if err := l.check(tool, args); err != nil {
		return nil, err
	}
	p.acted(l, tool)
	if answer, ok, err := p.callOwn(context.Background(), l, tool, args); ok {
		return answer, err
	}
	return nil, nil
}

// callOwn answers the tools that act for the plugin itself, rather than
// for whoever calls them: its notices, whose answers come back to it, and
// its signals, which carry its place in a chain. ok is false for the rest.
func (p *Plugins) callOwn(ctx context.Context, l limits, tool string, args map[string]any) (answer map[string]any, ok bool, err error) {
	switch tool {
	case "notify":
		if l.Draft != "" {
			answer, err = p.draftFor(l, args)
		} else {
			answer, err = p.notifyFor(l.Plugin, args)
		}
		return answer, true, err
	case "signal":
		return nil, true, p.signalFor(ctx, l, args)
	}
	return nil, false, nil
}

// acted notes that a run l allows just used tool, so an event it causes
// counts as one more plugin in its chain.
func (p *Plugins) acted(l limits, tool string) {
	p.live.Lock()
	p.lastHop, p.lastAct = l.Hop, time.Now()
	p.live.Unlock()
	p.used(l.Plugin, tool)
}

// hopNow is how many plugins in a row an event heard now follows.
// ponytail: an event within settle of any plugin's tool call counts as its
// doing, so two unrelated plugins close together can count as a chain.
func (p *Plugins) hopNow() int {
	p.live.Lock()
	defer p.live.Unlock()
	if time.Since(p.lastAct) < settle {
		return p.lastHop + 1
	}
	return 0
}
