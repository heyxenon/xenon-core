package bind

import (
	"encoding/json"
	"testing"

	"github.com/heyxenon/xenon/libxenon/thinking"
)

// quiet is an app that ignores Go's events.
type quiet struct{ noDevice }

func (quiet) Event(string, string) {}

// A model that finishes loading after another was chosen doesn't replace
// it, and the status says the model is loading until the last one chosen is
// in place.
func TestTheLastModelChosenWins(t *testing.T) {
	settings, _ := json.Marshal(map[string]any{"dir": t.TempDir(), "hostname": "mac", "zone": "UTC"})
	x, err := New(string(settings), quiet{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Stop)
	cloud := thinking.Models()[0]
	agent, _, err := x.newAgent(thinking.Model{Provider: string(cloud.ID), Name: cloud.Models[0].ID, Key: "key"})
	if err != nil {
		t.Fatal(err)
	}

	slow, chosen := x.choose(thinking.Model{}), x.choose(thinking.Model{}) // a local model loads, then one is chosen over it
	if got := x.status(nil).Key; got != "model.loading" {
		t.Errorf("while loading, the status is %q", got)
	}
	if x.use(agent, nil, "slow", slow) {
		t.Error("the slow model replaced the one chosen after it")
	}
	if !x.use(agent, nil, "chosen", chosen) {
		t.Fatal("the model chosen last wasn't put in place")
	}
	x.mu.Lock()
	model := x.config.State.Model
	x.mu.Unlock()
	if model != "chosen" {
		t.Errorf("the state says it answers with %q", model)
	}
	if got := x.status(nil).Key; got != "" {
		t.Errorf("once in place, the status is %q", got)
	}
}
