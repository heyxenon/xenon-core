package voice

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)

func at(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }

func TestWait(t *testing.T) {
	for _, c := range []struct {
		name  string
		since time.Duration
		open  bool
		want  time.Duration
	}{
		{"a closed line waits a second after the last words", 0, false, time.Second},
		{"part of the second is left", 600 * time.Millisecond, false, 400 * time.Millisecond},
		{"a second of quiet sends", time.Second, false, 0},
		{"long quiet sends at once", 5 * time.Second, false, 0},
		{"an open line waits up to eight seconds", 2 * time.Second, true, 6 * time.Second},
		{"an open line sends after eight seconds", 8 * time.Second, true, 0},
	} {
		tn := NewTurn(waits)
		tn.open = c.open
		if got := tn.wait(c.since); got != c.want {
			t.Errorf("%s: wait(%v) with the line open %v = %v, want %v", c.name, c.since, c.open, got, c.want)
		}
	}
}

func TestTurnWaitsForYouToFinish(t *testing.T) {
	type over struct {
		ms   int
		ask  string
		left time.Duration
	}
	for _, c := range []struct {
		name  string
		lines func(*Turn)
		overs []over
	}{
		{"nothing heard, nothing to send", func(*Turn) {}, []over{{0, "", 0}}},
		{"a pause under a second joins two halves into one turn", func(tn *Turn) {
			tn.Heard("what is the capital", at(0))
			tn.Hearing("of", at(800))
			tn.Heard("of France", at(1600))
		}, []over{{2500, "", 100 * time.Millisecond}, {2600, "what is the capital of France", 0}, {2700, "", 0}}},
		{"an open line holds the turn up to eight seconds", func(tn *Turn) {
			tn.Heard("open the", at(0))
			tn.Hearing("weather", at(100))
		}, []over{{8099, "", time.Millisecond}, {8100, "open the", 0}}},
		{"an empty line starts the second again", func(tn *Turn) {
			tn.Heard("hi there", at(0))
			tn.Heard("", at(900))
		}, []over{{1500, "", 400 * time.Millisecond}, {1900, "hi there", 0}}},
	} {
		tn := NewTurn(waits)
		c.lines(&tn)
		for _, o := range c.overs {
			if ask, left := tn.Over(at(o.ms)); ask != o.ask || left != o.left {
				t.Errorf("%s: at %d ms Over() = %q, %v; want %q, %v", c.name, o.ms, ask, left, o.ask, o.left)
			}
		}
	}
}

func TestStops(t *testing.T) {
	for said, want := range map[string]bool{
		"stop": true, "Stop.": true, "  never mind  ": true, "Cancel that!": true, "Hold on, ": true, "That's enough": true,
		"stop the music": false, "stop at the second one": false, "go to the bus stop": false, "": false,
	} {
		if got := Stops(said); got != want {
			t.Errorf("Stops(%q) = %v, want %v", said, got, want)
		}
	}
}
