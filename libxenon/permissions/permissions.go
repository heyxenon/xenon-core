// Package permissions asks the person for what the OS hasn't allowed xenon
// yet, such as the screen or the calendar, when a tool needs it.
//
// An access is named as the model reads it, e.g. "your calendar"; the app
// names each of its own, so the words fit its OS.
package permissions

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"
)

const (
	// askWait is how long the card waits for the person.
	askWait = 2 * time.Minute
	// notNowHolds is how long a Not now keeps xenon from asking again.
	notNowHolds = 30 * time.Minute
	// glance is how often xenon looks whether the person allowed it.
	glance = time.Second
)

// Card is the "Needs your OK" card the app shows: {"id","access"}, or {} for none.
type Card struct {
	ID     string `json:"id,omitempty"`
	Access string `json:"access,omitempty"`
}

// Asking keeps what the app said is allowed and asks the person for the rest.
type Asking struct {
	// Granted asks the app which of accesses are allowed now.
	Granted func(ctx context.Context, accesses []string) (map[string]bool, error)
	// Show has the app show card, or none when it is empty.
	Show func(card Card)
	// Changed hears the accesses the app last said aren't allowed, sorted.
	Changed func(lacking []string)

	asking sync.Mutex // one card at a time

	mu      sync.Mutex
	known   map[string]bool      // what the app last said of each access
	notNow  map[string]time.Time // until when each Not now holds
	card    Card
	answers chan bool
	now     func() time.Time // time.Now, but for tests
}

// Need returns nil once every one of accesses is allowed, asking the person
// for each that isn't; otherwise its error tells the model why it can't go on.
func (a *Asking) Need(ctx context.Context, accesses []string) error {
	a.asking.Lock()
	defer a.asking.Unlock()
	for _, access := range accesses {
		if err := a.need(ctx, access); err != nil {
			return err
		}
	}
	return nil
}

func (a *Asking) need(ctx context.Context, access string) error {
	if a.granted(ctx, access) {
		return nil
	}
	if a.heldOff(access) {
		return refusal(keptOff, access)
	}
	return a.ask(ctx, access)
}

// ask shows the card until the person allows access, says Not now, or doesn't answer.
func (a *Asking) ask(ctx context.Context, access string) error {
	ctx, cancel := context.WithTimeout(ctx, askWait)
	defer cancel()
	answers := a.showCard(access)
	defer a.hideCard()
	tick := time.NewTicker(glance)
	defer tick.Stop()
	for {
		select {
		case allow := <-answers:
			if !allow {
				a.holdOff(access)
				return refusal(saidNotNow, access)
			}
			// Allow opened the OS's own screen; the ticks see it allowed.
		case <-tick.C:
			if a.granted(ctx, access) {
				return nil
			}
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return refusal(nobodyAnswered, access)
			}
			return ctx.Err()
		}
	}
}

// Answer takes the person's answer to the card id: allow for Allow, false for Not now.
func (a *Asking) Answer(id string, allow bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if id == "" || id != a.card.ID {
		return errors.New("that card is gone")
	}
	select {
	case a.answers <- allow:
	default: // the last answer isn't taken yet
	}
	return nil
}

func (a *Asking) showCard(access string) chan bool {
	a.mu.Lock()
	a.card, a.answers = Card{ID: rand.Text(), Access: access}, make(chan bool, 1)
	card, answers := a.card, a.answers
	a.mu.Unlock()
	a.Show(card)
	return answers
}

func (a *Asking) hideCard() {
	a.mu.Lock()
	a.card, a.answers = Card{}, nil
	a.mu.Unlock()
	a.Show(Card{})
}

// granted asks the app about access. An access the app doesn't know, or an
// app that can't answer, counts as allowed: the tool then fails by itself.
func (a *Asking) granted(ctx context.Context, access string) bool {
	said, err := a.Granted(ctx, []string{access})
	if err != nil {
		return true
	}
	allowed, known := said[access]
	a.learn(said)
	return !known || allowed
}

// learn keeps what the app said, and tells Changed when that changes what's lacking.
func (a *Asking) learn(said map[string]bool) {
	a.mu.Lock()
	before := lacking(a.known)
	if a.known == nil {
		a.known = map[string]bool{}
	}
	maps.Copy(a.known, said)
	after := lacking(a.known)
	a.mu.Unlock()
	if a.Changed != nil && !slices.Equal(before, after) {
		a.Changed(after)
	}
}

func lacking(known map[string]bool) []string {
	var off []string
	for access, allowed := range known {
		if !allowed {
			off = append(off, access)
		}
	}
	slices.Sort(off)
	return off
}

func (a *Asking) heldOff(access string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.clock().Before(a.notNow[access])
}

// ponytail: kept in memory, so a restart of xenon forgets every Not now.
func (a *Asking) holdOff(access string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.notNow == nil {
		a.notNow = map[string]time.Time{}
	}
	a.notNow[access] = a.clock().Add(notNowHolds)
}

func (a *Asking) clock() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

// Lacking reads the accesses an app's error says a call needs, from
// {"needs":["your calendar"]}, or nil when err says something else.
func Lacking(err error) []string {
	if err == nil {
		return nil
	}
	var said struct {
		Needs []string `json:"needs"`
	}
	if json.Unmarshal([]byte(err.Error()), &said) != nil {
		return nil
	}
	return said.Needs
}
