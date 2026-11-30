package plugins

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/heyxenon/xenon/libxenon/internal/words"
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
	Title      string   `json:"title"`
	Tools      []string `json:"tools"`
	Hop        int      `json:"hop"`                  // how many plugins in a row set this run off
	FromNotice bool     `json:"fromNotice,omitempty"` // a notice set it off, so nothing it does reaches another device
}

func limitsOf(plugin Plugin, e Event, hop int) limits {
	return limits{Title: plugin.Title, Tools: plugin.Tools, Hop: hop, FromNotice: e.kind() == "notice"}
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
	case tool != "use_device":
		return nil
	case l.FromNotice:
		return refusal("plugins.refused_notice", words.Args{"title": l.Title})
	case inner == "use_device":
		return refusal("plugins.refused_nested", words.Args{"title": l.Title})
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

// refusal is an error that says the Word key says with args.
func refusal(key string, args words.Args) error {
	return errors.New(word(key, args))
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
// plugin started may make only the calls its plugin may.
func (p *Plugins) Guard(said, tool string, args map[string]any) error {
	l, ok := limitsIn(said)
	if !ok {
		return nil
	}
	if err := l.check(tool, args); err != nil {
		return err
	}
	p.chain.acted(l.Hop)
	return nil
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
