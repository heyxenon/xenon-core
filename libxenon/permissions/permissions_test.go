package permissions

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// app is a fake app: allowed says what the OS allows, and each card shown
// goes to cards.
type app struct {
	mu      sync.Mutex
	allowed map[string]bool
	cards   chan Card
}

func newAsking(allowed map[string]bool) (*Asking, *app) {
	fake := &app{allowed: allowed, cards: make(chan Card, 10)}
	a := New(App{
		Granted: func(_ context.Context, accesses []string) (map[string]bool, error) {
			fake.mu.Lock()
			defer fake.mu.Unlock()
			said := map[string]bool{}
			for _, access := range accesses {
				if allowed, ok := fake.allowed[access]; ok {
					said[access] = allowed
				}
			}
			return said, nil
		},
		Show: func(c Card) {
			if c.ID != "" {
				fake.cards <- c
			}
		},
	})
	return a, fake
}

func (f *app) allow(access string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.allowed[access] = true
}

func TestAllowedNeedsNoCard(t *testing.T) {
	a, fake := newAsking(map[string]bool{"your calendar": true})
	if err := a.Need(t.Context(), []string{"your calendar", "something the app doesn't know"}); err != nil {
		t.Fatal(err)
	}
	if len(fake.cards) > 0 {
		t.Fatal("asked for what was allowed")
	}
}

func TestAllowGoesOnOnceTheOSAllows(t *testing.T) {
	a, fake := newAsking(map[string]bool{"your calendar": false})
	done := make(chan error)
	go func() { done <- a.Need(t.Context(), []string{"your calendar"}) }()
	card := <-fake.cards
	if card.Access != "your calendar" {
		t.Fatalf("card for %q", card.Access)
	}
	if err := a.Answer(card.ID, true); err != nil {
		t.Fatal(err)
	}
	fake.allow("your calendar")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestNotNowHoldsThenAsksAgain(t *testing.T) {
	a, fake := newAsking(map[string]bool{"the screen": false})
	now := time.Now()
	a.now = func() time.Time { return now }
	done := make(chan error)
	go func() { done <- a.Need(t.Context(), []string{"the screen"}) }()
	card := <-fake.cards
	_ = a.Answer(card.ID, false)
	if err := <-done; err == nil || !strings.Contains(err.Error(), "Not now") {
		t.Fatalf("got %v", err)
	}

	if err := a.Need(t.Context(), []string{"the screen"}); err == nil || !strings.Contains(err.Error(), "didn't ask again") {
		t.Fatalf("asked again too soon: %v", err)
	}
	if len(fake.cards) > 0 {
		t.Fatal("showed a card while Not now held")
	}

	now = now.Add(notNowHolds)
	ctx, cancel := context.WithCancel(t.Context())
	go func() { done <- a.Need(ctx, []string{"the screen"}) }()
	<-fake.cards
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestChangedHearsWhatsLacking(t *testing.T) {
	a, fake := newAsking(map[string]bool{"your calendar": true, "the screen": false})
	var heard [][]string
	a.app.Changed = func(lacking []string) { heard = append(heard, lacking) }
	_ = a.Need(t.Context(), []string{"your calendar"})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	_ = a.Need(ctx, []string{"the screen"})
	fake.allow("the screen")
	_ = a.Need(t.Context(), []string{"the screen"})
	if len(heard) != 2 || len(heard[0]) != 1 || heard[0][0] != "the screen" || len(heard[1]) != 0 {
		t.Fatalf("heard %q", heard)
	}
}

func TestLacking(t *testing.T) {
	if got := Lacking(errors.New(`{"needs":["your files"]}`)); len(got) != 1 || got[0] != "your files" {
		t.Fatalf("got %q", got)
	}
	if Lacking(errors.New("There is no file called x.")) != nil {
		t.Fatal("read needs from a plain error")
	}
}

func TestRefusalCarriesTheHint(t *testing.T) {
	if err := refusal(keptOff, "screen control"); !strings.Contains(err.Error(), "Allow restricted settings") {
		t.Fatalf("got %v", err)
	}
}

// A tool waiting for another's card gives up when its own call ends.
func TestCancelledWhileAnotherAsks(t *testing.T) {
	a, fake := newAsking(map[string]bool{"the screen": false})
	go func() { _ = a.Need(t.Context(), []string{"the screen"}) }()
	<-fake.cards
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := a.Need(ctx, []string{"the screen"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

// An app that can't answer never counts as allowing.
func TestGrantedErrorIsNotAllowed(t *testing.T) {
	a := New(App{
		Granted: func(context.Context, []string) (map[string]bool, error) { return nil, errors.New("no app") },
		Show:    func(Card) { t.Error("asked without knowing") },
	})
	if err := a.Need(t.Context(), []string{"the screen"}); err == nil {
		t.Fatal("went ahead")
	}
}

func TestRetry(t *testing.T) {
	a, fake := newAsking(map[string]bool{"your files": true})
	runs := 0
	lacks := func() error {
		runs++
		return errors.New(`{"needs":["your files"]}`)
	}
	if err := a.Retry(t.Context(), lacks); err == nil || !strings.Contains(err.Error(), "still lacks your files") || runs != 2 {
		t.Fatalf("got %v after %d runs", err, runs)
	}
	if len(fake.cards) > 0 {
		t.Fatal("asked for what was allowed")
	}
	if err := a.Retry(t.Context(), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
}
