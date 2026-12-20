package tools

import "testing"

func TestFirstSentence(t *testing.T) {
	for in, want := range map[string]string{
		"Read one skill. Then act.":          "Read one skill.",
		"List the devices: phones and TVs.":  "List the devices:",
		"Press a key, such as ctrl+a or f5.": "Press a key, such as ctrl+a or f5.",
		"Wait 0.5 s; then look again.":       "Wait 0.5 s;",
		"":                                   "",
	} {
		if got := firstSentence(in); got != want {
			t.Errorf("firstSentence(%q) = %q, want %q", in, got, want)
		}
	}
}
