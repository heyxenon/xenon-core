package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"
)

const (
	codeLife  = 10 * time.Minute // how long a code can be typed
	mostCodes = 10_000           // so devices asking can't use up the million codes
)

var errTooManyCodes = errors.New("too many codes waiting")

// codes are the codes waiting to be typed, each for one device waiting to
// sign in. A code works once.
type codes struct {
	mu      sync.Mutex
	waiting map[string]waiting // by code
}

type waiting struct {
	registration string // the device's sign-in at Headscale
	device       string // its DeviceID, or "" from an older app
	until        time.Time
}

func newCodes() *codes {
	return &codes{waiting: map[string]waiting{}}
}

// make gives the device waiting at registration a new code, in place of any
// it had; device is its DeviceID.
func (c *codes) make(registration, device string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for code, w := range c.waiting {
		if w.registration == registration || now.After(w.until) {
			delete(c.waiting, code)
		}
	}
	if len(c.waiting) >= mostCodes {
		return "", errTooManyCodes
	}
	for {
		code := randomCode()
		if _, taken := c.waiting[code]; !taken {
			c.waiting[code] = waiting{registration: registration, device: device, until: now.Add(codeLife)}
			return code, nil
		}
	}
}

// take is the device waiting with code, while the code still works.
func (c *codes) take(code string) (waiting, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	w, found := c.waiting[code]
	delete(c.waiting, code)
	if !found || time.Now().After(w.until) {
		return waiting{}, false
	}
	return w, true
}

// giveBack lets code be typed again, for the rest of its time, after adding
// its device failed on Headscale's side.
func (c *codes) giveBack(code string, w waiting) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waiting[code] = w
}

func randomCode() string {
	n, _ := rand.Int(rand.Reader, big.NewInt(1_000_000)) // fails only for a max below 1
	return fmt.Sprintf("%06d", n)
}
