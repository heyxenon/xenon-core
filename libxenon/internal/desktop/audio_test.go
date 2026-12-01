package desktop

import (
	"testing"

	"github.com/heyxenon/xenon/libxenon/internal/sound"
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

// The device voice, which desktops don't have, counts as heard at once, and
// a hush counts from nothing again.
func TestToldSpeakAndHush(t *testing.T) {
	var h Host
	h.Told("hush", "{}")
	h.Told("speak", `{"text":"Héllo."}`)
	if played := h.Played(); played != 6 {
		t.Fatalf("played %d after speaking 6 characters", played)
	}
	h.Told("hush", "{}")
	if played := h.Played(); played != 0 {
		t.Fatalf("played %d after a hush", played)
	}
}
