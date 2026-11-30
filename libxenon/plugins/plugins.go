// Package plugins keeps the small programs xenon writes for the person and
// runs them on their schedules, through the device's own tools.
package plugins

import (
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

	"github.com/adhocore/gronx"
	"tailscale.com/atomicfile"
)

// soonest is how often a plugin may run at most, so the battery lasts.
const soonest = 15 * time.Minute

// nameRule is how a plugin's name looks, so it can't reach outside the
// plugins folder.
var nameRule = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Text is a plugin as the model writes it.
type Text struct {
	Name  string   `json:"name"`
	Title string   `json:"title"`
	About string   `json:"about"` // one sentence in the person's words
	When  string   `json:"when"`  // a cron line, in this device's time
	Tools []string `json:"tools"` // the only tools its code may call
	Code  string   `json:"code"`
}

// Plugin is a plugin as it is kept: off until the person turns it on.
type Plugin struct {
	Text
	On      bool   `json:"on"`
	Problem string `json:"problem,omitempty"` // why its last run failed
}

// Plugins are the plugins kept in Dir.
type Plugins struct {
	Dir  string
	Zone *time.Location    // the device's time zone, which When is in
	Tell func(string, any) // tells the app of the event "plugins"
	mu   sync.Mutex        // one change to the files at a time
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
	if err := check(t, time.Now().In(p.Zone)); err != nil {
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

// SetOn turns a plugin on or off.
func (p *Plugins) SetOn(name string, on bool) error {
	return p.change(name, func(plugin *Plugin) { plugin.On = on })
}

// Remove removes a plugin.
func (p *Plugins) Remove(name string) error {
	p.mu.Lock()
	err := os.Remove(p.file(name))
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

// changed tells the app the plugins now.
func (p *Plugins) changed() {
	list, err := p.List()
	if err == nil {
		p.Tell("plugins", list)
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
func check(t Text, now time.Time) error {
	switch {
	case !nameRule.MatchString(t.Name):
		return errors.New("name is lower-case words joined by hyphens, such as evening-ring.")
	case t.Title == "" || t.About == "":
		return errors.New("A plugin needs a title and an about.")
	case strings.TrimSpace(t.Code) == "":
		return errors.New("code is empty.")
	}
	return checkWhen(t.When, now)
}

// checkWhen checks a schedule, and that its runs in the next day are
// soonest apart.
func checkWhen(when string, now time.Time) error {
	if !gronx.IsValid(when) {
		return fmt.Errorf("when is a cron line, such as \"0 8 * * 1-5\", not %q.", when)
	}
	next, err := gronx.NextTickAfter(when, now, false)
	if err != nil {
		return fmt.Errorf("when never comes: %v.", err)
	}
	for next.Before(now.Add(24 * time.Hour)) {
		after, err := gronx.NextTickAfter(when, next, false)
		if err != nil {
			return nil
		}
		if after.Sub(next) < soonest {
			return errors.New("when runs at most every 15 minutes, so the battery lasts.")
		}
		next = after
	}
	return nil
}

func noPlugin(name string) error {
	return fmt.Errorf("There is no plugin called %s.", name)
}
