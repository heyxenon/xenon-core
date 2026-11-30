package plugins

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"tailscale.com/atomicfile"
)

const keptRuns = 50

// Ran is one time something set a plugin off, and how that went.
type Ran struct {
	At      time.Time `json:"at"`
	Trigger string    `json:"trigger"`         // the event's kind, such as "time"
	Outcome string    `json:"outcome"`         // ran, late, skipped, failed or refused
	Tools   []string  `json:"tools,omitempty"` // the tools it used, in the order it first used them
	Why     string    `json:"why,omitempty"`   // why it was skipped, failed or refused
}

// Pause is the switch that stops every plugin, and when it last changed,
// so the devices follow whichever changed it last.
type Pause struct {
	On bool      `json:"on"`
	At time.Time `json:"at"`
}

// Runs lists a plugin's last runs, newest first.
func (p *Plugins) Runs(name string) ([]Ran, error) {
	if _, err := p.Get(name); err != nil {
		return nil, err
	}
	p.history.Lock()
	defer p.history.Unlock()
	runs, err := p.readRuns(name)
	slices.Reverse(runs)
	return runs, err
}

// record keeps r as plugin name's newest run.
func (p *Plugins) record(name string, r Ran) {
	p.editRuns(name, func(runs []Ran) []Ran {
		runs = append(runs, r)
		return runs[max(0, len(runs)-keptRuns):]
	})
}

// used notes that plugin name's newest run used tool. A plugin that thinks
// on another device has no runs here, so nothing is noted.
func (p *Plugins) used(name, tool string) {
	p.editRuns(name, func(runs []Ran) []Ran {
		if last := len(runs) - 1; last >= 0 && !slices.Contains(runs[last].Tools, tool) {
			runs[last].Tools = append(runs[last].Tools, tool)
		}
		return runs
	})
}

// failed marks plugin name's newest run as failed with err.
func (p *Plugins) failed(name string, err error) {
	p.editRuns(name, func(runs []Ran) []Ran {
		if last := len(runs) - 1; last >= 0 {
			runs[last].Outcome, runs[last].Why = "failed", err.Error()
		}
		return runs
	})
}

func (p *Plugins) editRuns(name string, edit func([]Ran) []Ran) {
	if !nameRule.MatchString(name) {
		return
	}
	p.history.Lock()
	defer p.history.Unlock()
	runs, err := p.readRuns(name)
	if err != nil {
		return
	}
	data, err := json.Marshal(edit(runs))
	if err == nil && os.MkdirAll(filepath.Dir(p.runsFile(name)), 0o755) == nil {
		atomicfile.WriteFile(p.runsFile(name), data, 0o644)
	}
}

func (p *Plugins) readRuns(name string) ([]Ran, error) {
	runs := []Ran{}
	data, err := os.ReadFile(p.runsFile(name))
	if errors.Is(err, os.ErrNotExist) {
		return runs, nil
	}
	if err != nil {
		return nil, err
	}
	return runs, json.Unmarshal(data, &runs)
}

func (p *Plugins) runsFile(name string) string {
	return filepath.Join(p.Dir, "runs", name+".json")
}

// Paused is the Pause switch now.
func (p *Plugins) Paused() Pause {
	var pause Pause
	if data, err := os.ReadFile(p.pauseFile()); err == nil {
		json.Unmarshal(data, &pause)
	}
	return pause
}

// SetPaused turns the Pause switch to pause, unless it changed later
// already, and reports whether it took pause.
func (p *Plugins) SetPaused(pause Pause) (bool, error) {
	p.mu.Lock()
	was := p.Paused()
	changed := pause.At.After(was.At)
	var err error
	if changed {
		data, _ := json.Marshal(pause)
		if err = os.MkdirAll(filepath.Dir(p.pauseFile()), 0o755); err == nil {
			err = atomicfile.WriteFile(p.pauseFile(), data, 0o644)
		}
	}
	p.mu.Unlock()
	if err != nil || !changed {
		return false, err
	}
	p.changed()
	return true, nil
}

// pauseFile is in a folder of its own, since every .json beside the
// plugins is one.
func (p *Plugins) pauseFile() string { return filepath.Join(p.Dir, "all", "paused.json") }
