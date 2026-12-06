// Package permissions asks the person for what the OS hasn't allowed xenon
// yet, such as the screen or the calendar, when a tool needs it.
//
// An access is named as the model reads it, e.g. "your calendar"; the app
// names each of its own, so the words fit its OS. Go's own tools need
// "files" to reach outside xenon's folder.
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
	// AskWait is how long xenon waits for the person to answer.
	AskWait = 2 * time.Minute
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

// App is what asking needs from the app.
type App struct {
	// Granted asks the app which of accesses are allowed now; it leaves out
	// those it doesn't know.
	Granted func(ctx context.Context, accesses []string) (map[string]bool, error)
	// Show has the app show card, or none when it is empty.
	Show func(card Card)
	// Changed hears the accesses the app last said aren't allowed, sorted.
	Changed func(lacking []string)
}

// Asking keeps what the app said is allowed and asks the person for the rest.
type Asking struct {
	app  App
	slot chan struct{} // one card at a time
	now  func() time.Time

	mu      sync.Mutex
	known   map[string]bool      // what the app last said of each access
	notNow  map[string]time.Time // until when each Not now holds
	card    Card
	answers chan bool
}

func New(app App) *Asking {
	return &Asking{app: app, slot: make(chan struct{}, 1), now: time.Now}
}

// Need returns nil once every one of accesses is allowed, asking the person
// for each that isn't; otherwise its error tells the model why it can't go on.
func (a *Asking) Need(ctx context.Context, accesses []string) error {
	select {
	case a.slot <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-a.slot }()
	for _, access := range accesses {
		if err := a.need(ctx, access); err != nil {
			return err
		}
	}
	return nil
}

// Retry runs call, and once more after asking for what its first run lacked.
// An app's gate fails before the tool does anything, so the second run is
// the tool's first real one.
func (a *Asking) Retry(ctx context.Context, call func() error) error {
	err := call()
	needs := Lacking(err)
	if needs == nil {
		return err
	}
	if err := a.Need(ctx, needs); err != nil {
		return err
	}
	err = call()
	if still := Lacking(err); still != nil {
		return refusal(stillLacking, still[0])
	}
	return err
}

func (a *Asking) need(ctx context.Context, access string) error {
	allowed, err := a.granted(ctx, access)
	if err != nil {
		return err
	}
	if allowed {
		return nil
	}
	if a.heldOff(access) {
		return refusal(keptOff, access)
	}
	return a.ask(ctx, access)
}

// ask shows the card until the person allows access, says Not now, or doesn't answer.
func (a *Asking) ask(ctx context.Context, access string) error {
	ctx, cancel := context.WithTimeout(ctx, AskWait)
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
			if allowed, err := a.granted(ctx, access); err == nil && allowed {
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

// showCard and hideCard tell the app under mu, so a late hide never clears the next card.
func (a *Asking) showCard(access string) chan bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.card, a.answers = Card{ID: rand.Text(), Access: access}, make(chan bool, 1)
	a.app.Show(a.card)
	return a.answers
}

func (a *Asking) hideCard() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.card, a.answers = Card{}, nil
	a.app.Show(Card{})
}

// granted asks the app about access. One the app doesn't know is allowed:
// nothing on this device can switch it on.
func (a *Asking) granted(ctx context.Context, access string) (bool, error) {
	said, err := a.app.Granted(ctx, []string{access})
	if err != nil {
		return false, err
	}
	a.learn(said)
	allowed, known := said[access]
	return !known || allowed, nil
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
	if a.app.Changed != nil && !slices.Equal(before, after) {
		a.app.Changed(after)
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
	return a.now().Before(a.notNow[access])
}

// Not now is kept in memory only: after a restart, asking again is fair.
func (a *Asking) holdOff(access string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.notNow == nil {
		a.notNow = map[string]time.Time{}
	}
	a.notNow[access] = a.now().Add(notNowHolds)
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
