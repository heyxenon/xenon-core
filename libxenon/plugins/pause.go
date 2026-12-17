package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"tailscale.com/atomicfile"
)

// Pause is the switch that stops every plugin, and when it last changed,
// so the devices follow whichever changed it last.
type Pause struct {
	On bool      `json:"on"`
	At time.Time `json:"at"`
}

// Paused is the Pause switch now.
func (p *Plugins) Paused() Pause {
	var pause Pause
	if data, err := os.ReadFile(p.pauseFile()); err == nil {
		_ = json.Unmarshal(data, &pause)
	}
	return pause
}

// SetPaused turns the Pause switch to pause, unless it changed later
// already, and reports whether it took pause.
func (p *Plugins) SetPaused(pause Pause) (bool, error) {
	p.mu.Lock()
	changed := pause.At.After(p.Paused().At)
	var err error
	if changed {
		data, _ := json.Marshal(pause)
		if err = os.MkdirAll(p.Dir, 0o755); err == nil {
			err = atomicfile.WriteFile(p.pauseFile(), data, 0o644)
		}
	}
	p.mu.Unlock()
	if err != nil || !changed {
		return false, err
	}
	p.Changed()
	return true, nil
}

func (p *Plugins) pauseFile() string { return filepath.Join(p.Dir, "paused.json") }
