package control

import (
	"slices"
	"testing"
)

func TestKeyPress(t *testing.T) {
	inputs, err := KeyPress("ctrl+shift+t")
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, in := range inputs {
		if in.Key.Down {
			said = append(said, in.Key.Name+" down")
		} else {
			said = append(said, in.Key.Name+" up")
		}
	}
	if want := []string{"ctrl down", "shift down", "t down", "t up", "shift up", "ctrl up"}; !slices.Equal(said, want) {
		t.Errorf("ctrl+shift+t pressed %v", said)
	}
	if _, err := KeyPress("hyper+a"); err == nil || err.Error() != "There is no modifier called hyper." {
		t.Errorf("hyper+a gave %v", err)
	}
	if _, err := KeyPress("volumeUp"); err != nil {
		t.Errorf("volumeUp gave %v", err)
	}
}
