package voice

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	code   = regexp.MustCompile("```[\\s\\S]*?```|`[^`]*`")
	link   = regexp.MustCompile(`\[([^\]]+)]\([^)]*\)`)
	marks  = regexp.MustCompile(`[*_~>#]+`)
	rules  = regexp.MustCompile(`(?m)^\s*[-=]{3,}\s*$`)
	spaces = regexp.MustCompile(`\s+`)
)

// NextSpeakable is the start of a reply still being written that can be
// spoken now: its first sentence or line, or, while nothing is being spoken
// yet, its first clause or first words, as c says. It is "" until one is
// ready.
func NextSpeakable(written string, started bool, c Config) string {
	if end := strings.IndexAny(written, ".!?\n"); end >= 0 {
		return written[:end+1]
	}
	if started {
		return ""
	}
	cut := -1
	if at := strings.IndexAny(written[min(c.EarlyClauseLetters, len(written)):], ",;:"); at >= 0 {
		cut = c.EarlyClauseLetters + at + 1
	}
	if words := wordsEnd(written, c.EarlyWords); words >= 0 && (cut < 0 || words < cut) {
		cut = words
	}
	if cut < 0 {
		return ""
	}
	return written[:cut]
}

// wordsEnd is where text's first n words and the spaces after them end, or
// -1 while it has fewer, or its last is still being written.
func wordsEnd(text string, n int) int {
	at := len(text) - len(strings.TrimLeftFunc(text, unicode.IsSpace))
	for range n {
		word := strings.IndexFunc(text[at:], unicode.IsSpace)
		if word < 0 {
			return -1
		}
		at = len(text) - len(strings.TrimLeftFunc(text[at+word:], unicode.IsSpace))
	}
	return at
}

// Speakable is a piece of a reply as it is read out: code, link addresses,
// markdown marks and rules left out.
func Speakable(piece string) string {
	piece = code.ReplaceAllString(piece, " ")
	piece = link.ReplaceAllString(piece, "$1")
	piece = marks.ReplaceAllString(piece, "")
	piece = rules.ReplaceAllString(piece, " ")
	return strings.TrimSpace(spaces.ReplaceAllString(piece, " "))
}
