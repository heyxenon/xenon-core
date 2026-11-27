package tools

import (
	"errors"
	"time"
)

// waitLimit is how long a tool waits for something the person may have to
// answer first, such as a permission prompt.
var waitLimit = time.Minute

var errWaiting = errors.New("The device didn't answer in time; it may be waiting for the person, for example to answer a permission prompt.")

// appWait is how long Go waits for one of the app's tools: a minute, unless
// the catalogue gives the tool longer.
func appWait(name string) time.Duration {
	if e, ok := entryNamed(name); ok && e.WaitSeconds > 0 {
		return time.Duration(e.WaitSeconds) * time.Second
	}
	return waitLimit
}

// readWithinLimit reads a path with read, which the system can hold until the person
// answers a prompt, as macOS does before an app reads a protected folder. It
// stops waiting after waitLimit; the read itself can't be stopped, so it
// runs on.
func readWithinLimit[T any](read func(path string) (T, error), path string) (T, error) {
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
	case <-time.After(waitLimit):
		var none T
		return none, errWaiting
	}
}
