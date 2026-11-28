// Package wait bounds how long a tool waits for something the person may
// have to answer first, such as a permission prompt.
package wait

import (
	"errors"
	"time"
)

// Limit is how long a tool waits; a test shortens it.
var Limit = time.Minute

var ErrWaiting = errors.New("The device didn't answer in time; it may be waiting for the person, for example to answer a permission prompt.")

// Read reads a path with read, which the system can hold until the person
// answers a prompt, as macOS does before an app reads a protected folder. It
// stops waiting after Limit; the read itself can't be stopped, so it runs on.
func Read[T any](read func(path string) (T, error), path string) (T, error) {
	type answer struct {
		value T
		err   error
	}
	done := make(chan answer, 1)
	go func() {
		value, err := read(path)
		done <- answer{value, err}
	}()
	select {
	case a := <-done:
		return a.value, a.err
	case <-time.After(Limit):
		var none T
		return none, ErrWaiting
	}
}
