// Package voice is talking to xenon out loud: hearing, the wake word, the
// owner's voice, talk mode and speaking the reply (README.md).
package voice

import (
	"strings"
	"time"
	"unicode"
)

// Turn holds what the person says until their turn is over, and tells
// xenon's own voice, heard back through the mic, from the person cutting in.
type Turn struct {
	over, lineOpen, ownFor time.Duration // Config's TurnOverSeconds, LineOpenSeconds and OwnWordsSeconds
	cutIn, ownPercent      int           // Config's CutInWords and OwnWordsPercent

	held, line string
	open       bool // a line is still being said
	from       time.Time
	replied    string    // what xenon said lately
	repliedAt  time.Time // when it last said, or was heard saying, any of it
}

// NewTurn is a turn that waits for the person, and tells xenon's own voice
// from theirs, as c says.
func NewTurn(c Config) Turn {
	return Turn{over: seconds(c.TurnOverSeconds), lineOpen: seconds(c.LineOpenSeconds), ownFor: seconds(c.OwnWordsSeconds),
		cutIn: c.CutInWords, ownPercent: c.OwnWordsPercent}
}

// Hearing takes the words of a line speech to text is still hearing. It
// says whether xenon should stop speaking: cutIn words, heard while it
// speaks, that aren't its own.
func (t *Turn) Hearing(words string, speaking bool, now time.Time) (cut bool) {
	t.line, t.open = words, true
	if speaking {
		t.repliedAt = now
	}
	if t.held != "" {
		t.from = now
	}
	return speaking && len(strings.Fields(words)) >= t.cutIn && !t.own(words, now)
}

// Heard takes a line speech to text has finished. Its words join the turn
// unless they are xenon's own; heard while xenon speaks, they stop it.
func (t *Turn) Heard(words string, speaking bool, now time.Time) (cut bool) {
	t.line, t.open = "", false
	if t.own(words, now) {
		return false
	}
	if words = strings.TrimSpace(words); words != "" {
		t.held = strings.TrimSpace(t.held + " " + words)
	}
	if t.held != "" {
		t.from = now
	}
	return speaking && words != ""
}

// Spoke notes a piece xenon says, so that hearing it back is not taken for
// the person.
func (t *Turn) Spoke(piece string, now time.Time) {
	if now.Sub(t.repliedAt) >= t.ownFor {
		t.replied = ""
	}
	t.replied += " " + piece
	t.repliedAt = now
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

// own says whether a line heard is xenon's own voice: ownPercent of its
// words said by xenon within ownFor.
func (t *Turn) own(heard string, now time.Time) bool {
	if now.Sub(t.repliedAt) > t.ownFor {
		return false
	}
	said := map[string]bool{}
	for _, w := range wordsOf(t.replied) {
		said[w] = true
	}
	heardWords, ours := wordsOf(heard), 0
	for _, w := range heardWords {
		if said[w] {
			ours++
		}
	}
	return len(heardWords) > 0 && ours*100 >= len(heardWords)*t.ownPercent
}

// wordsOf is text's words, lower case, without punctuation.
func wordsOf(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '\''
	})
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

// Missed is the person's next ask after they cut xenon off, telling the
// model what they did not hear.
func Missed(unheard, ask string) string {
	if unheard = strings.TrimSpace(unheard); unheard == "" {
		return ask
	}
	return "(I stopped you before I heard: \"" + unheard + "\")\n\n" + ask
}
