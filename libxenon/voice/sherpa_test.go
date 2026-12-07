package voice

import (
	"strings"
	"testing"
)

// A line speech to text looped on is dropped; one said once, or a word
// said twice, isn't.
func TestLooped(t *testing.T) {
	for words, want := range map[string]bool{
		strings.Repeat("I have to say that ", 20):                 true,
		"the website of " + strings.Repeat("the website of ", 12): true,
		"Remind me to call home when I leave work this evening.":  false,
		"stop stop": false,
		"":          false,
	} {
		if got := looped(words, 2.4); got != want {
			t.Errorf("looped(%q) = %v, want %v", words, got, want)
		}
	}
}
