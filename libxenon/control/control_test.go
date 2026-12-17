package control

import (
	"fmt"
	"testing"

	"github.com/heyxenon/xenon-core/libxenon/network"
)

func TestTyped(t *testing.T) {
	reports, err := typed("Ab")
	if err != nil {
		t.Fatal(err)
	}
	want := "[{1 [2 0 0 0 0 0 0 0]} {1 [2 0 4 0 0 0 0 0]} {1 [2 0 0 0 0 0 0 0]} {1 [0 0 0 0 0 0 0 0]} {1 [0 0 5 0 0 0 0 0]} {1 [0 0 0 0 0 0 0 0]}]"
	if got := fmt.Sprint(reports); got != want {
		t.Errorf("typed(Ab) = %s, want %s", got, want)
	}
	if _, err := typed("é"); err == nil {
		t.Error("typed(é) gave no error")
	}
}

func TestKey(t *testing.T) {
	var h held
	var got []Report
	for _, k := range []Key{{"ctrl", true}, {"c", true}, {"c", false}, {"ctrl", false}, {"home", true}, {"f5", true}, {"volumeUp", true}} {
		r, err := h.key(k)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, r...)
	}
	want := "[{1 [1 0 0 0 0 0 0 0]} {1 [1 0 6 0 0 0 0 0]} {1 [1 0 0 0 0 0 0 0]} {1 [0 0 0 0 0 0 0 0]} {3 [35 2]} {1 [0 0 62 0 0 0 0 0]} {3 [233 0]}]"
	if fmt.Sprint(got) != want {
		t.Errorf("ctrl+c, home, f5, volumeUp = %s, want %s", fmt.Sprint(got), want)
	}
	if _, err := h.key(Key{"f13", true}); err == nil {
		t.Error("an unknown key gave no error")
	}
}

func TestPointed(t *testing.T) {
	finger := handOn(true, network.Android)
	if got := fmt.Sprint(finger.pointed(0.5, 0.25, 1)); got != "[{[{4 [3 0 64 0 32]}] 0 0}]" {
		t.Errorf("finger down at 0.5, 0.25 = %s", got)
	}
	if got := fmt.Sprint(finger.released()[3]); got != "{4 [0 0 64 0 32]}" {
		t.Errorf("finger released = %s", got)
	}

	pointer := handOn(true, network.IOS)
	if got := fmt.Sprint(pointer.pointed(0.5, 0.25, 1)); got != "[{[{5 [0 0 64 0 32 0]}] 80000000 0} {[{5 [1 0 64 0 32 0]}] 8000000 0}]" {
		t.Errorf("pointer at 0.5, 0.25 = %s", got)
	}
	// held from y 8192 to 8847: three steps of at most glideStep, then let go there
	if got := fmt.Sprint(pointer.pointed(0.5, 0.27, 1)); got != "[{[{5 [1 0 64 218 32 0]} {5 [1 0 64 180 33 0]} {5 [1 0 64 143 34 0]}] 8000000 0}]" {
		t.Errorf("pointer held to 0.5, 0.27 = %s", got)
	}
	if got := fmt.Sprint(pointer.pointed(0.5, 0.27, 0)); got != "[{[] 8000000 0} {[{5 [0 0 64 143 34 0]}] 80000000 0}]" {
		t.Errorf("pointer let go at 0.5, 0.27 = %s", got)
	}
	if got := pointer.pointed(0.5, 0.27, 0); got != nil {
		t.Errorf("pointer left at 0.5, 0.27 = %v, want nothing", got)
	}
	// 2 notches down go as +2, since an iPhone's content follows the wheel
	if got := fmt.Sprint(pointer.wheeled(-100)); got != "[{[{5 [0 0 64 143 34 2]}] 8000000 0}]" {
		t.Errorf("pointer wheel by -100 = %s", got)
	}

	mouse := handOn(false, network.IOS)
	strokes := mouse.pointed(0.5, 0.25, 1) // to the corner, then 151, 134 units, then left down
	if len(strokes) != 3 || len(strokes[0].reports) != 50 || len(strokes[1].reports) != 8 {
		t.Fatalf("mouse to 0.5, 0.25 = %d strokes", len(strokes))
	}
	if got := fmt.Sprint(strokes[0].reports[0], strokes[1].reports[0], strokes[2].reports[0]); got != "{2 [0 129 129 0]} {2 [0 19 17 0]} {2 [1 0 0 0]}" {
		t.Errorf("mouse to 0.5, 0.25 = %s", got)
	}
	if got := fmt.Sprint(mouse.wheeled(-100)); got != "[{[{2 [1 0 0 254]}] 8000000 0}]" {
		t.Errorf("wheel by -100 = %s", got)
	}
}
