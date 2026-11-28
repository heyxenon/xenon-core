package wait

import (
	"testing"
	"time"
)

// A read held by a prompt gives up after the limit with a sentence.
func TestRead(t *testing.T) {
	Limit = 10 * time.Millisecond
	t.Cleanup(func() { Limit = time.Minute })
	held := make(chan struct{})
	defer close(held)

	prompted := func(string) (int, error) {
		<-held
		return 0, nil
	}
	if _, err := Read(prompted, "Downloads"); err != ErrWaiting {
		t.Errorf("a held read gave %v", err)
	}
}
