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
			tn.Heard("what is the capital", false, at(0))
			tn.Hearing("of", false, at(800))
			tn.Heard("of France", false, at(1600))
		}, []over{{2500, "", 100 * time.Millisecond}, {2600, "what is the capital of France", 0}, {2700, "", 0}}},
		{"an open line holds the turn up to eight seconds", func(tn *Turn) {
			tn.Heard("open the", false, at(0))
			tn.Hearing("weather", false, at(100))
		}, []over{{8099, "", time.Millisecond}, {8100, "open the", 0}}},
		{"an empty line starts the second again", func(tn *Turn) {
			tn.Heard("hi there", false, at(0))
			tn.Heard("", false, at(900))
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

func TestCutIn(t *testing.T) {
	story := "Once upon a time there was a fox who lived by the river."
	for _, c := range []struct {
		name     string
		heard    string
		open     bool
		speaking bool
		ms       int
		cut      bool
		held     string
	}{
		{"two words of the person stop xenon", "tell me a joke instead", true, true, 500, true, ""},
		{"one word on an open line does not", "tell", true, true, 500, false, ""},
		{"nothing to stop while quiet", "tell me a joke", true, false, 500, false, ""},
		{"xenon's own words heard back do not", "upon a time there was", true, true, 500, false, ""},
		{"seven in ten of its own words still count as its own", "once upon a time there was a cat dog cow", true, true, 500, false, ""},
		{"six in ten do not", "once upon a time there was cat dog cow pig", true, true, 500, true, ""},
		{"a finished line of one word stops xenon", "wait", false, true, 500, true, "wait"},
		{"a finished line of its own words is dropped", "a fox by the river", false, true, 500, false, ""},
		{"its own words four seconds on are still its own", "a fox by the river", false, false, 4000, false, ""},
		{"after that they are the person's", "a fox by the river", false, false, 4001, false, "a fox by the river"},
	} {
		tn := NewTurn(waits)
		tn.Spoke(story, at(0))
		var cut bool
		if c.open {
			cut = tn.Hearing(c.heard, c.speaking, at(c.ms))
		} else {
			cut = tn.Heard(c.heard, c.speaking, at(c.ms))
		}
		if cut != c.cut {
			t.Errorf("%s: cut = %v", c.name, cut)
		}
		if c.open {
			tn.Heard("", false, at(c.ms))
		}
		if got := tn.Said(); got != c.held {
			t.Errorf("%s: held %q, want %q", c.name, got, c.held)
		}
	}
}

// Pieces said one after the other are words apart, not run together.
func TestOwnWordsAcrossPieces(t *testing.T) {
	tn := NewTurn(waits)
	tn.Spoke("Hello there", at(0))
	tn.Spoke("How are you?", at(100))
	if tn.Hearing("there how", true, at(200)) {
		t.Fatal("xenon's own words across two pieces cut it off")
	}
}

func TestOwnWordsWhileALongReplyIsSpoken(t *testing.T) {
	tn := NewTurn(waits)
	tn.Spoke("Here is the whole recipe for bread.", at(0))
	if tn.Hearing("the whole recipe", true, at(10000)) {
		t.Fatal("its own words cut it off while it was still speaking them")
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

func TestMissedComesFirst(t *testing.T) {
	if got := Missed(" the rest ", "Go on"); got != "(I stopped you before I heard: \"the rest\")\n\nGo on" {
		t.Fatalf("missed: %q", got)
	}
	if got := Missed(" ", "Go on"); got != "Go on" {
		t.Fatalf("nothing missed: %q", got)
	}
}
