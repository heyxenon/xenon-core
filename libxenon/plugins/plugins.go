// Package plugins keeps the small programs xenon writes for the person and
// runs them when something sets them off: their code through the device's
// own tools, or their prompt through its model.
package plugins

import (
	"context"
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

// hears reports whether e sets plugin off.
func (plugin Plugin) hears(e Event) bool {
	return slices.ContainsFunc(plugin.When, func(t Trigger) bool { return t.hears(e) })
}

// Plugin is a plugin as it is kept: off until the person turns it on.
type Plugin struct {
	Text
	On      bool      `json:"on"`
	Ran     time.Time `json:"ran,omitzero"`
	Problem string    `json:"problem,omitempty"` // why its last run failed
}

// Plugins are the plugins kept in Dir.
type Plugins struct {
	Dir   string
	Zone  *time.Location    // the device's time zone, which When is in
	Hears []string          // the events this device's app hears, such as "notice"
	Tell  func(string, any) // tells the app of the event "plugins"
	Tools mcp.Transport     // the device's tools, which code calls

	// Send delivers a signal to a device's Hear, this one's when device is "".
	Send func(ctx context.Context, device string, s Signal) error

	// Think starts a chat with text, which the device's model answers.
	Think func(ctx context.Context, text string) error

	mu      sync.Mutex        // one change to the files at a time
	history sync.Mutex        // one change to the runs at a time
	live    sync.Mutex        // guards what follows
	running map[string]bool   // by name, the plugins running now
	power   *charge           // the power as the app last told it
	notices map[string]string // by key, the text of each notice heard
	drafts  map[string]draft  // by their notices' IDs, the replies waiting for Send
	looked  time.Time         // when Due last looked for schedules
	lastAct time.Time         // when a plugin last used a tool
	lastHop int               // and how many plugins in a row had set it off
}

// List lists the plugins by title.
func (p *Plugins) List() ([]Plugin, error) {
	files, err := filepath.Glob(filepath.Join(p.Dir, "*.json"))
	if err != nil {
		return nil, err
	}
	list := []Plugin{}
	for _, file := range files {
		plugin, err := read(file)
		if err != nil {
			return nil, err
		}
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
	p.mu.Lock()
	err := save(p.file(t.Name), Plugin{Text: t})
	p.mu.Unlock()
	if err != nil {
		return err
	}
	p.changed()
	return nil
}

// Get is the plugin called name.
func (p *Plugins) Get(name string) (Plugin, error) {
	plugin, err := read(p.file(name))
	if err != nil {
		return plugin, noPlugin(name)
	}
	return plugin, nil
}

// SetOn turns a plugin on or off.
func (p *Plugins) SetOn(name string, on bool) error {
	return p.change(name, func(plugin *Plugin) { plugin.On = on })
}

// Remove removes a plugin, and what it keeps.
func (p *Plugins) Remove(name string) error {
	p.mu.Lock()
	err := os.Remove(p.file(name))
	if err == nil {
		err = errors.Join(os.RemoveAll(p.storageFile(name)), os.RemoveAll(p.runsFile(name)))
	}
	p.mu.Unlock()
	if errors.Is(err, os.ErrNotExist) {
		return noPlugin(name)
	}
	if err != nil {
		return err
	}
	p.changed()
	return nil
}

// change changes a kept plugin.
func (p *Plugins) change(name string, edit func(*Plugin)) error {
	p.mu.Lock()
	file := p.file(name)
	plugin, err := read(file)
	if err == nil {
		edit(&plugin)
		err = save(file, plugin)
	}
	p.mu.Unlock()
	if errors.Is(err, os.ErrNotExist) {
		return noPlugin(name)
	}
	if err != nil {
		return err
	}
	p.changed()
	return nil
}

// changed tells the app the plugins now, and when the next is due.
func (p *Plugins) changed() {
	list, err := p.List()
	if err == nil {
		p.Tell("plugins", list)
		p.Tell("plugins.next", map[string]any{"at": nextDue(list, time.Now().In(p.Zone))})
	}
}

// file is where a plugin is kept. A name that isn't one names no file.
func (p *Plugins) file(name string) string {
	if !nameRule.MatchString(name) {
		return ""
	}
	return filepath.Join(p.Dir, name+".json")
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
	case (strings.TrimSpace(t.Code) == "") == (strings.TrimSpace(t.Prompt) == ""):
		return errors.New("A plugin has code, or a prompt if it thinks, not both.")
	case slices.ContainsFunc(t.Tools, func(tool string) bool { return slices.Contains(never, tool) }):
		return fmt.Errorf("A plugin never pays, unlocks or changes security settings, so it can't use %s.", strings.Join(never, ", "))
	}
	return checkWhen(t.When, now, hears)
}

func noPlugin(name string) error {
	return fmt.Errorf("There is no plugin called %s.", name)
}
