package voice

import (
	"context"
	"crypto/rand"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Talk is talk mode in one chat: it hears the person's turn out, asks it in
// the chat as typing does, and speaks the reply as it is written (reply.go):
// in the natural voice once it is ready, and the device's own voice until
// then.
type Talk struct {
	Ask    func(chat, text string) error // asks text in chat, as the composer's send does
	Stop   func(chat string)             // stops chat's turn, as its Stop button does
	Tell   func(topic string, v any)     // tells the app "talk", "speak" and "hush"
	Speech func(pcm []byte)              // plays the natural voice's sound, in order with "speak" and "hush"
	Played func() int64                  // what the app played since the last "hush": samples of Speech, characters of "speak"
	Behind func() bool                   // sound has come that hearing hasn't heard yet
	Config Config

	mu    sync.Mutex
	chat  string // talk is on in it; "" while off
	turn  Turn
	over  *time.Timer // ends the turn once the person has finished
	aloud bool        // the reply being written is spoken
	reply string      // what is written of it and not yet spoken
	said  int64       // handed to the app since the last "hush", as Played counts it

	voice  *http.Client       // the natural voice it speaks in; nil: the device voice
	next   *http.Client       // the natural voice, once ready, until the device voice is heard out
	queue  []string           // pieces waiting for the natural voice
	saying bool               // sayQueue runs
	ctx    context.Context    // the natural voice's pieces since the last "hush"
	hushed context.CancelFunc // cancels ctx
}

// Set turns talk on in chat, as the mic button does, or off: off drops what
// was heard and hushes. Chat "" starts a new chat, which the event "talk"
// names.
func (t *Talk) Set(chat string, on bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !on {
		t.off()
		return
	}
	t.start(chat)
}

// start turns talk on in chat, or a new chat for "". t.mu is held.
func (t *Talk) start(chat string) {
	if chat == "" {
		chat = rand.Text() // named here, so the event "talk" can name it
	}
	if t.chat == "" {
		t.turn = NewTurn(t.Config)
	}
	t.chat = chat
	t.Tell("talk", map[string]any{"chat": chat, "on": true})
}

// off ends talk. t.mu is held.
func (t *Talk) off() {
	if t.chat == "" {
		return
	}
	t.hush()
	t.Tell("talk", map[string]any{"chat": t.chat, "on": false})
	t.chat, t.turn = "", Turn{}
	if t.over != nil {
		t.over.Stop()
	}
}

// On is the chat talk is on in, or "".
func (t *Talk) On() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.chat
}

// Listens says whether hearing listens now: while talk is on, but not while
// xenon speaks, as the mic would hear its voice as the person's.
func (t *Talk) Listens() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.chat != "" && !t.speaking()
}

// Heard takes a line speech to text heard, Done once it is finished; the
// turn is asked once the person has finished.
func (t *Talk) Heard(h Heard) {
	t.mu.Lock()
	if t.chat == "" {
		t.mu.Unlock()
		return
	}
	if h.Done {
		t.turn.Heard(h.Words, time.Now())
	} else {
		t.turn.Hearing(h.Words, time.Now())
	}
	t.mu.Unlock()
	t.end()
}

// end asks the turn if the person has finished, or waits for them; not
// while hearing is behind the mic, as the words after a pause may be
// waiting there.
func (t *Talk) end() {
	t.mu.Lock()
	var ask string
	left := seconds(t.Config.BehindSeconds)
	if t.Behind == nil || t.turn.Said() == "" || !t.Behind() {
		ask, left = t.turn.Over(time.Now())
	}
	if left > 0 {
		if t.over == nil {
			t.over = time.AfterFunc(left, t.end)
		} else {
			t.over.Reset(left)
		}
	}
	chat := t.chat
	t.mu.Unlock()
	switch ask = strings.TrimSpace(ask); {
	case ask == "" || chat == "":
	case Stops(ask):
		t.Hush()
		t.Stop(chat)
	default:
		if err := t.Ask(chat, ask); err != nil {
			t.Tell("talk", map[string]any{"chat": chat, "on": true, "why": err.Error()})
		}
	}
}
