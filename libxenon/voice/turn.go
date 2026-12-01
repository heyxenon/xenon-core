// Package voice is xenon's voice: speech to text, and when the person's
// turn is over (README.md).
package voice

import (
	"strings"
	"time"
)

// Turn holds what the person says until their turn is over.
type Turn struct {
	over, lineOpen time.Duration // Config's TurnOverSeconds and LineOpenSeconds

	held, line string
	open       bool // a line is still being said
	from       time.Time
}

// NewTurn is a turn that waits for the person as c says.
func NewTurn(c Config) Turn {
	return Turn{over: seconds(c.TurnOverSeconds), lineOpen: seconds(c.LineOpenSeconds)}
}

// Hearing takes the words of a line speech to text is still hearing.
func (t *Turn) Hearing(words string, now time.Time) {
	t.line, t.open = words, true
	if t.held != "" {
		t.from = now
	}
}

// Heard takes a line speech to text has finished: its words join the turn.
func (t *Turn) Heard(words string, now time.Time) {
	t.line, t.open = "", false
	if words = strings.TrimSpace(words); words != "" {
		t.held = strings.TrimSpace(t.held + " " + words)
	}
	if t.held != "" {
		t.from = now
	}
}

// Over hands over the turn once the person has finished: a pause after the
// last words, or a longer one while a line is still open. Until then
// it says how long is left; with nothing held it returns nothing.
func (t *Turn) Over(now time.Time) (ask string, left time.Duration) {
	if t.held == "" {
		return "", 0
	}
	if left = t.wait(now.Sub(t.from)); left > 0 {
		return "", left
	}
	ask, t.held = t.held, ""
	return ask, 0
}

// Speaking says whether the person is saying a line now.
func (t *Turn) Speaking() bool { return t.open }

// Said is what the person has said of the turn so far, without the last
// word of a line still being heard, which speech to text may yet change.
func (t *Turn) Said() string {
	line := t.line
	if t.open {
		line = line[:max(strings.LastIndexByte(strings.TrimSpace(line), ' '), 0)]
	}
	return strings.TrimSpace(t.held + " " + line)
}

// wait is how long the turn still waits, since the person's last words.
func (t *Turn) wait(since time.Duration) time.Duration {
	pause := t.over
	if t.open {
		pause = t.lineOpen
	}
	return max(pause-since, 0)
}

var stops = map[string]bool{
	"stop": true, "stop it": true, "stop stop": true, "cancel": true, "cancel that": true,
	"never mind": true, "nevermind": true, "forget it": true, "wait": true, "wait wait": true,
	"hold on": true, "that's enough": true, "thats enough": true, "enough": true,
}

// Stops says whether what the person said asks xenon to stop, as the Stop
// button does. A longer ask that only contains "stop" is an ask.
func Stops(said string) bool {
	return stops[strings.TrimSpace(strings.Trim(strings.ToLower(strings.TrimSpace(said)), ".!,?"))]
}
