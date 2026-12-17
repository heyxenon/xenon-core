package desktop

import (
	"testing"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/sound"
)

// The speaker plays what is queued, then quiet, and counts only what it
// played. No device is opened.
func TestPlayerPulls(t *testing.T) {
	p := &player{queue: []float32{0.5, 0.25, 1}}
	out := make([]byte, 4*2)
	p.pull(out)
	if got := sound.Floats(out); got[0] != 0.5 || got[1] != 0.25 || p.played != 2 {
		t.Fatalf("played %v, counted %d", got, p.played)
	}
	out = make([]byte, 4*3)
	p.pull(out)
	if got := sound.Floats(out); got[0] != 1 || got[1] != 0 || got[2] != 0 || p.played != 3 {
		t.Fatalf("played %v, counted %d", got, p.played)
	}
}

// The device voice counts a piece once it is said, or found it can't be,
// and a hush counts from nothing again.
func TestToldSpeakAndHush(t *testing.T) {
	var h Host
	h.Told("hush", "{}")
	h.Told("speak", `{"text":"Héllo."}`)
	for end := time.Now().Add(10 * time.Second); h.Played() != 6; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("played %d 10 s after speaking 6 characters", h.Played())
		}
	}
	h.Told("hush", "{}")
	if played := h.Played(); played != 0 {
		t.Fatalf("played %d after a hush", played)
	}
}
