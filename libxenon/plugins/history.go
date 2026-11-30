package plugins

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"tailscale.com/atomicfile"

	"github.com/heyxenon/xenon/libxenon/internal/words"
)

const keptRuns = 50

// The outcomes of a run.
const (
	outcomeRan     = "ran"
	outcomeLate    = "late" // ran long after its time
	outcomeSkipped = "skipped"
	outcomeFailed  = "failed"
	outcomeRefused = "refused"
)

// Ran is one time something set a plugin off, and how that went.
type Ran struct {
	At      time.Time `json:"at"`
	Trigger string    `json:"trigger"`         // the event's kind, such as "time"
	Outcome string    `json:"outcome"`         // ran, late, skipped, failed or refused
	Tools   []string  `json:"tools,omitempty"` // the tools it used, in the order it first used them
	Why     string    `json:"why,omitempty"`   // why it was late, skipped, failed or refused: a Word as JSON, or what its code threw
}

// Runs lists a plugin's last runs, newest first.
func (p *Plugins) Runs(name string) ([]Ran, error) {
	if _, err := p.Get(name); err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	runs, err := p.readRuns(name)
	slices.Reverse(runs)
	return runs, err
}

// record keeps r as plugin name's newest run, unless the plugin was removed
// meanwhile. Runs that can't be read start again.
func (p *Plugins) record(name string, r Ran) {
	file, err := p.file(name)
	if err != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, err := os.Stat(file); err != nil {
		return
	}
	runs, _ := p.readRuns(name)
	runs = append(runs, r)
	data, _ := json.Marshal(runs[max(0, len(runs)-keptRuns):])
	atomicfile.WriteFile(p.runsFile(name), data, 0o644)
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
	return filepath.Join(p.Dir, name, "runs.json")
}

// word is the Word key says with args, as JSON, which the app shows in the
// person's language.
func word(key string, args words.Args) string {
	return (&words.Word{Key: key, Args: args}).Error()
}
