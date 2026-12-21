package words

import "testing"

func TestEnglishFillsTheHoles(t *testing.T) {
	err := &Word{Key: "bluetooth.no_keyboard", Args: Args{"device": "iphone-2"}}
	want := "No Bluetooth keyboard is paired with iphone-2. Pair one in iphone-2's Bluetooth settings."
	if got := err.English(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if unknown := (&Word{Key: "no.such_word"}); unknown.English() != unknown.Error() {
		t.Errorf("a word English lacks should stay as it is, got %q", unknown.English())
	}
}
