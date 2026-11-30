package plugins

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/heyxenon/xenon/libxenon/internal/words"
)

const (
	mostHop   = 3                // how many plugins in a row may set each other off
	settle    = 10 * time.Second // how long after a plugin's tool call an event counts as set off by it
	guardWait = 30 * time.Second // how long a thinking plugin's own tool may take, such as a signal to another device
)

// otherDevice are the tools that reach another device, which a run that a
// notice set off may not use.
var otherDevice = []string{"use_device", "send_files"}

// never are the tools no plugin may use, since it runs while nobody watches:
// they could pay, unlock or change security settings, or change the plugins.
var never = []string{"write_plugin", "remove_plugin", "bluetooth_pair", "bluetooth_forget", "share_screen", "run_command", "run_shortcut"}

// limits are what one run of a plugin may do. A plugin that thinks carries
// them in its message, so the device whose model answers it checks them too.
type limits struct {
	Plugin     string   `json:"plugin"`
	Title      string   `json:"title"`
	Tools      []string `json:"tools"`
	Hop        int      `json:"hop"`                  // how many plugins in a row set this run off
	FromNotice bool     `json:"fromNotice,omitempty"` // a notice set it off, so nothing it does reaches another device
	Device     string   `json:"device,omitempty"`     // where the plugin lives, which a model on another device answers for
	Draft      string   `json:"draft,omitempty"`      // the notice whose reply its notify drafts, for xenon.ask
}

// limitsOf is what a run of plugin for t may do. A run that a notice set
// off, or a signal from such a run, keeps to this device.
func limitsOf(plugin Plugin, t trigger) limits {
	fromNotice := t.Event.fromNotice() || t.FromNotice
	return limits{Plugin: plugin.Name, Title: plugin.Title, Tools: plugin.Tools, Hop: t.Hop, FromNotice: fromNotice}
}

// check says why the run may not call tool with args, if it may not: a tool
// it doesn't list, also through use_device, one no plugin may use, or, set
// off by a notice, another device at all, so what the notice said stays here.
// Its reasons are Words, which the app shows and the model reads.
func (l limits) check(tool string, args map[string]any) error {
	inner, _ := args["tool"].(string)
	switch {
	case slices.Contains(never, tool):
		return neverErr(l.Title, tool)
	case !slices.Contains(l.Tools, tool):
		return refusal("plugins.refused_tool", words.Args{"title": l.Title, "tool": tool})
	case l.FromNotice && slices.Contains(otherDevice, tool):
		return refusal("plugins.refused_notice", words.Args{"title": l.Title})
	case tool != "use_device":
		return nil
	case inner == "use_device":
		return refusal("plugins.refused_nested", words.Args{"title": l.Title})
	case inner == "signal":
		return refusal("plugins.refused_signal", words.Args{"title": l.Title})
	case slices.Contains(never, inner):
		return neverErr(l.Title, inner)
	case !slices.Contains(l.Tools, inner):
		return refusal("plugins.refused_tool", words.Args{"title": l.Title, "tool": inner})
	}
	return nil
}

// neverErr says that the plugin titled title may not use tool, one no
// plugin may use.
func neverErr(title, tool string) error {
	return refusal("plugins.refused_never", words.Args{"title": title, "tool": tool})
}

// refusal is an error that says the Word key says with args. A run it
// ends is recorded as refused, not failed.
func refusal(key string, args words.Args) error {
	return refusedError(word(key, args))
}

// refusedError is a refusal: xenon's own reason, a Word as JSON, for a call
// the limits of the run don't allow.
type refusedError string

func (r refusedError) Error() string { return string(r) }

// wordError is xenon's own reason, a Word as JSON, which the app shows as
// it is; any other error's text is someone else's, such as what a plugin's
// code threw.
type wordError string

func (w wordError) Error() string { return string(w) }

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
func (p *Plugins) Guard(ctx context.Context, said, tool string, args map[string]any) (map[string]any, error) {
	l, ok := limitsIn(said)
	if !ok {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, guardWait)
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
	if p.IsHere(l.Device) {
		p.used(l.Plugin, tool) // a plugin on another device keeps its runs there
	}
	switch tool {
	case "notify":
		return p.notifyHome(ctx, l, args)
	case "signal":
		return map[string]any{}, p.signalFor(ctx, l, args)
	}
	return nil, nil
}

// notifyHome posts a thinking plugin's notice, or the reply it drafts, on
// the device it lives on, which may not be the one whose model answers it.
func (p *Plugins) notifyHome(ctx context.Context, l limits, args map[string]any) (map[string]any, error) {
	path := "/plugins/" + url.PathEscape(l.Plugin) + "/notices"
	switch {
	case p.IsHere(l.Device) && l.Draft != "":
		return p.draftFor(l, args)
	case p.IsHere(l.Device):
		return p.notifyFor(l.Plugin, args)
	case l.Draft != "":
		path = "/plugins/" + url.PathEscape(l.Plugin) + "/drafts"
		args = map[string]any{"key": l.Draft, "text": args["text"]}
	}
	var posted map[string]any
	err := p.Call(ctx, l.Device, "POST", path, args, &posted)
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
