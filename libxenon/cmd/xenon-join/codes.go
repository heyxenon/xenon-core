package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	"tailscale.com/tailcfg"
)

const (
	codeLife  = 10 * time.Minute // how long a code can be typed
	mostCodes = 10_000           // so devices asking can't use up the six-digit codes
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
	id           string // its DeviceID
	until        time.Time
}

func newCodes() *codes {
	return &codes{waiting: map[string]waiting{}}
}

// make gives the device waiting at registration a new code of digits
// digits, in place of any it had; device is its DeviceID.
func (c *codes) make(registration, device string, digits int) (string, error) {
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
		code := randomCode(digits)
		if _, taken := c.waiting[code]; !taken {
			c.waiting[code] = waiting{registration: registration, id: device, until: now.Add(codeLife)}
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

func randomCode(digits int) string {
	most := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)), nil)
	n, _ := rand.Int(rand.Reader, most) // fails only for a max below 1
	return fmt.Sprintf("%0*d", digits, n)
}

const (
	networkMisses = 10 // wrong codes one network may type in an hour
	allMisses     = 30 // wrong codes all networks together may type in a minute
)

// misses are the wrong codes typed lately, by network and in all, so
// someone guessing from many accounts still gets few tries.
type misses struct {
	mu        sync.Mutex
	byNetwork map[tailcfg.UserID][]time.Time
	all       []time.Time
}

func newMisses() *misses {
	return &misses{byNetwork: map[tailcfg.UserID][]time.Time{}}
}

// allowed tells whether network may type a code now.
func (m *misses) allowed(network tailcfg.UserID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.all = since(m.all, now.Add(-time.Minute))
	mine := since(m.byNetwork[network], now.Add(-time.Hour))
	if len(mine) == 0 {
		delete(m.byNetwork, network)
	} else {
		m.byNetwork[network] = mine
	}
	return len(mine) < networkMisses && len(m.all) < allMisses
}

// add counts a wrong code network typed.
func (m *misses) add(network tailcfg.UserID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.all = append(m.all, now)
	m.byNetwork[network] = append(m.byNetwork[network], now)
}

// since is the times in order after from.
func since(times []time.Time, from time.Time) []time.Time {
	i := 0
	for i < len(times) && !times[i].After(from) {
		i++
	}
	return times[i:]
}
