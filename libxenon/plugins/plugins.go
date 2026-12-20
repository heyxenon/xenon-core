// Package plugins keeps the small programs xenon writes for the person and
// runs them when something sets them off: their code through the device's
// own tools, or their prompt through its model.
package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"tailscale.com/atomicfile"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// nameRule is how a plugin's name looks, so it can't reach outside the
// plugins folder.
var nameRule = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Text is a plugin as the model writes it: code, or a prompt for a
// plugin that thinks.
type Text struct {
	Name   string    `json:"name"`
	Title  string    `json:"title"`
	About  string    `json:"about"`           // one sentence in the person's words
	When   []Trigger `json:"when"`            // what sets it off, any of them
	Tools  []string  `json:"tools,omitempty"` // the only tools it may use
	Code   string    `json:"code,omitempty"`
	Prompt string    `json:"prompt,omitempty"` // what the model does each time, in the person's words
}

// OnlySchedules reports whether t is set off only by schedules, so it can
// run on any device that keeps time.
func (t Text) OnlySchedules() bool {
	return len(t.When) > 0 && !slices.ContainsFunc(t.When, func(trigger Trigger) bool { return trigger.At == "" })
}

// hears reports whether e sets plugin off.
func (plugin Plugin) hears(e Event) bool {
	return slices.ContainsFunc(plugin.When, func(t Trigger) bool { return t.hears(e) })
}

// Plugin is a plugin as it is kept: off until the person turns it on.
type Plugin struct {
	Text
	On      bool      `json:"on"`
	OnSince time.Time `json:"onSince,omitzero"` // when it was last turned on
	Ran     time.Time `json:"ran,omitzero"`
	Problem string    `json:"problem,omitempty"` // why its last run failed
	Next    time.Time `json:"next,omitzero"`     // when its next schedule comes while it is on; only in List, never kept
	Review  string    `json:"review,omitempty"`  // what the app's review shows, as reviewOf; only in List, never kept
}

// Plugins are the plugins kept in Dir.
type Plugins struct {
	Dir   string
	Zone  *time.Location // the device's time zone, which When is in
	Hears []string       // the events this device's app hears, such as "notice"
	// NoticeReply is whether this device's notices can show a reply box.
	NoticeReply bool
	Tell        func(string, any) // tells the app of the event "plugins"
	Tools       mcp.Transport     // the device's tools, which code calls
	// Post has the app show a notice, and fails when it couldn't, as when
	// the person turned xenon's notifications off.
	Post func(ctx context.Context, n Notice) error

	// Think starts a chat with text, which the device's model answers.
	Think func(ctx context.Context, text string) error

	Self func() string // this device's name on the network, or "" off it
	// ThinksHere reports whether this device's own model answers its chats,
	// rather than another device's.
	ThinksHere func() bool
	// Call calls a route of another device's plugins, such as to post a
	// notice there.
	Call func(ctx context.Context, device, method, path string, in, out any) error

	mu       sync.Mutex           // one change to the files at a time
	live     sync.Mutex           // guards what follows
	running  map[string]bool      // by name, the plugins running now
	waiting  map[string]trigger   // by name, the person's latest answer to a running plugin, which runs next
	tools    map[string][]string  // by name, the tools each run under way used, in the order it first used them
	looked   time.Time            // when Due last looked for schedules
	next     time.Time            // when the app was last told the next schedule comes
	toldNext bool                 // whether the app was told it yet
	asked    map[string]time.Time // by plugin, when its code last had the model think with xenon.ask
	drafts   map[string]draft     // by their notices' IDs, the replies waiting for Send

	power   power // the power as the app last told it
	notices seen  // the notices heard, so one told again sets nothing off
	chain   chain // plugins setting each other off
}

// List lists the plugins by title.
func (p *Plugins) List() ([]Plugin, error) {
	files, err := filepath.Glob(filepath.Join(p.Dir, "*", "plugin.json"))
	if err != nil {
		return nil, err
	}
	list := []Plugin{}
	for _, file := range files {
		plugin, err := read(file)
		if err != nil {
			return nil, err
		}
		if plugin.On {
			plugin.Next = plugin.nextTick(time.Now().In(p.Zone))
		}
		plugin.Review = reviewOf(plugin.Text)
		list = append(list, plugin)
	}
	slices.SortFunc(list, func(a, b Plugin) int { return strings.Compare(a.Title, b.Title) })
	return list, nil
}

// Write keeps a plugin, replacing one of the same name. It is off, since
// the person hasn't seen this code yet.
func (p *Plugins) Write(t Text) error {
	if err := check(t, time.Now().In(p.Zone), p.Hears); err != nil {
		return err
	}
	file, err := p.file(t.Name)
	if err != nil {
		return err
	}
	p.mu.Lock()
	err = save(file, Plugin{Text: t})
	p.mu.Unlock()
	if err != nil {
		return err
	}
	p.Changed()
	return nil
}

// Get is the plugin called name.
func (p *Plugins) Get(name string) (Plugin, error) {
	file, err := p.file(name)
	if err != nil {
		return Plugin{}, err
	}
	plugin, err := read(file)
	if err != nil {
		return plugin, noPlugin(name)
	}
	return plugin, nil
}

// TurnOnReviewed turns a plugin on from this device's own app, where the
// person saw what reviewed, its Review in List, stands for. A store build
// turns on only a plugin that is still what the person saw.
func (p *Plugins) TurnOnReviewed(name, reviewed string) error {
	plugin, err := p.Get(name)
	if err != nil {
		return err
	}
	if network.Store && reviewed != reviewOf(plugin.Text) {
		return &words.Word{Key: "plugins.changed_since", Args: words.Args{"title": plugin.Title}}
	}
	return p.SetOn(name, true)
}

// reviewOf stands for what the review before On shows: the code or prompt,
// the tools and the triggers.
func reviewOf(t Text) string {
	shown, _ := json.Marshal([]any{t.Code, t.Prompt, t.Tools, t.When})
	sum := sha256.Sum256(shown)
	return hex.EncodeToString(sum[:])
}

// SetOn turns a plugin on or off.
func (p *Plugins) SetOn(name string, on bool) error {
	return p.change(name, func(plugin *Plugin) {
		if on && !plugin.On {
			plugin.OnSince = time.Now()
		}
		plugin.On = on
	})
}

// Remove removes a plugin, with what it stored and its runs.
func (p *Plugins) Remove(name string) error {
	file, err := p.file(name)
	if err != nil {
		return err
	}
	p.mu.Lock()
	_, err = os.Stat(file)
	if err == nil {
		err = os.RemoveAll(filepath.Dir(file))
	}
	p.mu.Unlock()
	if errors.Is(err, os.ErrNotExist) {
		return noPlugin(name)
	}
	if err != nil {
		return err
	}
	p.Changed()
	return nil
}

// change changes a kept plugin and tells the app.
func (p *Plugins) change(name string, edit func(*Plugin)) error {
	if err := p.edit(name, edit); err != nil {
		return err
	}
	p.Changed()
	return nil
}

// edit changes a kept plugin.
func (p *Plugins) edit(name string, edit func(*Plugin)) error {
	file, err := p.file(name)
	if err != nil {
		return err
	}
	p.mu.Lock()
	plugin, err := read(file)
	if err == nil {
		edit(&plugin)
		err = save(file, plugin)
	}
	p.mu.Unlock()
	if errors.Is(err, os.ErrNotExist) {
		return noPlugin(name)
	}
	return err
}

// Changed tells the app the plugins now, as after each change here, or one
// on another device that this one asked for, and when the next is due.
func (p *Plugins) Changed() {
	list, err := p.List()
	if err == nil {
		p.Tell("plugins", list)
		p.tellNext(list, time.Now().In(p.Zone))
	}
}

// thinksHere reports whether this device's own model answers its chats;
// with nobody to say, it does.
func (p *Plugins) thinksHere() bool {
	return p.ThinksHere == nil || p.ThinksHere()
}

// here is this device's name, or "" off the network.
func (p *Plugins) here() string {
	if p.Self == nil {
		return ""
	}
	return p.Self()
}

// IsHere reports whether device names this device: "", or its own name.
func (p *Plugins) IsHere(device string) bool {
	return device == "" || device == p.here()
}

// file is where the plugin called name is kept, in a folder of its own with
// what it stores and its runs. A name that breaks nameRule names no plugin,
// so it never reaches outside Dir.
func (p *Plugins) file(name string) (string, error) {
	if !nameRule.MatchString(name) {
		return "", noPlugin(name)
	}
	return filepath.Join(p.Dir, name, "plugin.json"), nil
}

func read(file string) (Plugin, error) {
	var plugin Plugin
	data, err := os.ReadFile(file)
	if err != nil {
		return plugin, err
	}
	return plugin, json.Unmarshal(data, &plugin)
}

func save(file string, plugin Plugin) error {
	data, err := json.MarshalIndent(plugin, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return atomicfile.WriteFile(file, data, 0o644)
}

// check says what is wrong with t, in words the model can fix.
func check(t Text, now time.Time, hears []string) error {
	switch {
	case !nameRule.MatchString(t.Name):
		return errors.New("name is lower-case words joined by hyphens, such as evening-ring.")
	case t.Title == "" || t.About == "":
		return errors.New("A plugin needs a title and an about.")
	case !exactlyOne(t.Code, t.Prompt):
		return errors.New("A plugin has code, or a prompt if it thinks, not both.")
	}
	for _, tool := range t.Tools {
		if slices.Contains(never, tool) {
			return neverErr(t.Title, tool)
		}
	}
	return checkWhen(t.When, now, hears)
}

// exactlyOne reports whether exactly one of code and prompt says something.
func exactlyOne(code, prompt string) bool {
	hasCode := strings.TrimSpace(code) != ""
	hasPrompt := strings.TrimSpace(prompt) != ""
	return hasCode != hasPrompt
}

// word is the Word key says with args, as JSON, which the app shows in the
// person's language.
func word(key string, args words.Args) string {
	return (&words.Word{Key: key, Args: args}).Error()
}

func noPlugin(name string) error {
	return fmt.Errorf("There is no plugin called %s.", name)
}
