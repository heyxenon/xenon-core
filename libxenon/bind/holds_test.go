package bind

import (
	"slices"
	"sync"
	"testing"
	"time"
)

// The tools let go of a device they took control of once the turn ends,
// or once they pressed nothing for the idle wait, whichever comes first;
// never of one the person controls.
func TestHolds(t *testing.T) {
	var mu sync.Mutex
	var released []string
	h := newHolds(200*time.Millisecond, func(device string) {
		mu.Lock()
		defer mu.Unlock()
		released = append(released, device)
	})
	releasedNow := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(released)
	}

	h.keep("pixel", true)
	h.keep("mac", false) // the person's
	h.releaseAll()
	if got := releasedNow(); !slices.Equal(got, []string{"pixel"}) {
		t.Fatalf("the turn's end let go of %v", got)
	}
	time.Sleep(400 * time.Millisecond)
	if got := releasedNow(); len(got) != 1 {
		t.Fatalf("a hold let go of at the turn's end was let go of again: %v", got)
	}

	h.keep("tv", true)
	h.drop("tv") // the person presses on it now
	h.keep("iphone", true)
	time.Sleep(120 * time.Millisecond)
	h.keep("iphone", false) // a press while held keeps it
	time.Sleep(120 * time.Millisecond)
	if got := releasedNow(); len(got) != 1 {
		t.Fatalf("a device pressed on was let go of: %v", got)
	}
	time.Sleep(400 * time.Millisecond)
	if got := releasedNow(); !slices.Equal(got, []string{"pixel", "iphone"}) {
		t.Fatalf("idle let go of %v", got)
	}
}
