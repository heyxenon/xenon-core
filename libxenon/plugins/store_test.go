//go:build store

package plugins

import (
	"testing"
	"time"
)

// A store build turns a plugin on only as the person saw it, and
// runs it now only once it is on.
func TestStoreTurnsOnOnlyWhatWasSeen(t *testing.T) {
	p := &Plugins{Dir: t.TempDir(), Zone: time.UTC, Tell: func(string, any) {}}
	text := Text{Name: "evening-ring", Title: "Evening ring", About: "Rings at 9.", When: []Trigger{{At: "0 21 * * *"}}, Code: "ring()"}
	if err := p.Write(text); err != nil {
		t.Fatal(err)
	}
	if err := p.RunNow(t.Context(), text.Name); err == nil {
		t.Error("ran a plugin that is off")
	}
	seen := reviewOf(text)
	text.Tools = []string{"ring"}
	if err := p.Write(text); err != nil {
		t.Fatal(err)
	}
	if err := p.TurnOnReviewed(text.Name, seen); err == nil {
		t.Error("turned on tools the person didn't see")
	}
	if err := p.TurnOnReviewed(text.Name, reviewOf(text)); err != nil {
		t.Fatal(err)
	}
}
