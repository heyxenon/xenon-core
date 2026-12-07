package voice

import "testing"

// early is how soon xenon.jsonc has a reply's first words spoken.
var early = Config{EarlyClauseLetters: 12, EarlyWords: 8}

func TestNextSpeakable(t *testing.T) {
	for _, c := range []struct {
		name, written string
		started       bool
		want          string
	}{
		{"nothing yet", "", false, ""},
		{"a whole sentence", "Sure. Here it", true, "Sure."},
		{"a question", "Ready? Go", true, "Ready?"},
		{"a line", "Steps\n1. Open", true, "Steps\n"},
		{"half a sentence waits while speaking", "Your flight leaves at six, and", true, ""},
		{"a clause goes first while quiet", "Your flight leaves at six, and", false, "Your flight leaves at six,"},
		{"a clause in the first twelve letters waits", "Well, here is", false, ""},
		{"eight words go first while quiet", "one two three four five six seven eight nine", false, "one two three four five six seven eight "},
		{"seven words wait", "one two three four five six seven", false, ""},
		{"an eighth word still being written waits", "one two three four five six seven eight", false, ""},
		{"eight words before a clause", "one two three four five six seven eight nine, ten", false, "one two three four five six seven eight "},
		{"a clause before eight words", "It is twenty past nine, and the kettle is on", false, "It is twenty past nine,"},
	} {
		if got := NextSpeakable(c.written, c.started, early); got != c.want {
			t.Errorf("%s: NextSpeakable(%q, %v) = %q, want %q", c.name, c.written, c.started, got, c.want)
		}
	}
}

func TestSpeakable(t *testing.T) {
	for written, want := range map[string]string{
		"**Sure**, see [the docs](https://example.com/docs).": "Sure, see the docs.",
		"Run `ls -la` now.":                 "Run now.",
		"```go\nx := 1\n```":                "",
		"## Steps\n":                        "Steps",
		"> a _quoted_   line":               "a quoted line",
		"---\n":                             "",
		"It's ~10 minutes away.":            "It's 10 minutes away.",
		"Twenty-two degrees, with no rain.": "Twenty-two degrees, with no rain.",
	} {
		if got := Speakable(written); got != want {
			t.Errorf("Speakable(%q) = %q, want %q", written, got, want)
		}
	}
}
