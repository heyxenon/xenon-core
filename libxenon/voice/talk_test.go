package voice

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

// app is talk's app: it keeps what it was told and asked.
type app struct {
	mu     sync.Mutex
	events []string // "topic body"
	asked  []string // "chat: text"
	stops  int
}

func (a *app) tell(topic string, v any) {
	body, _ := json.Marshal(v)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, topic+" "+string(body))
}

func (a *app) ask(chat, text string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked = append(a.asked, chat+": "+text)
	return nil
}

func (a *app) asks() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.asked...)
}

func (a *app) stop(string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stops++
}

func (a *app) told(topic string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var bodies []string
	for _, e := range a.events {
		if t, body, _ := strings.Cut(e, " "); t == topic {
			bodies = append(bodies, body)
		}
	}
	return bodies
}

// waitFor waits until done says so, for at most 5 s.
func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited 5 s for %s", what)
		}
	}
}

// waits are the turn settings these tests count on: a second, or 8 s for an open line.
var waits = Config{TurnOverSeconds: 1, LineOpenSeconds: 8, BehindSeconds: 0.1}

func newTalk(a *app) *Talk {
	return &Talk{Ask: a.ask, Stop: a.stop, Tell: a.tell, Config: waits}
}

// A turn is asked once, a second after its last words, and two lines with
// a short pause between are one turn.
func TestTalkAsks(t *testing.T) {
	a := &app{}
	talk := newTalk(a)
	talk.Set("c1", true)
	talk.Heard(Heard{Words: "hi there", Done: true})
	talk.Heard(Heard{Words: "how are you", Done: true})
	waitFor(t, "the ask", func() bool { return len(a.asks()) > 0 })
	time.Sleep(1200 * time.Millisecond)
	if asked := a.asks(); len(asked) != 1 || asked[0] != "c1: hi there how are you" {
		t.Fatalf("asked %q", asked)
	}
	talk.Set("c1", false)
	if told := a.told("talk"); len(told) != 2 || told[1] != `{"chat":"c1","on":false}` {
		t.Fatalf("told talk %q", told)
	}
}

// "Stop" said as a whole turn stops the chat's turn instead of asking it.
func TestTalkStops(t *testing.T) {
	a := &app{}
	talk := newTalk(a)
	talk.Set("c1", true)
	talk.Heard(Heard{Words: "Stop.", Done: true})
	waitFor(t, "the stop", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.stops == 1 })
	if asked := a.asks(); len(asked) != 0 {
		t.Fatalf("asked %q", asked)
	}
}
