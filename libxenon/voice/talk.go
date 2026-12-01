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
// then. The person cuts in by talking over it, and their next ask is told
// what they missed.
type Talk struct {
	Ask    func(chat, text string) error // asks text in chat, as the composer's send does
	Stop   func(chat string)             // stops chat's turn, as its Stop button does
	Tell   func(topic string, v any)     // tells the app "talk", "speak" and "hush"
	Speech func(pcm []byte)              // plays the natural voice's sound, in order with "speak" and "hush"
	Played func() int64                  // what the app played since the last "hush": samples of Speech, characters of "speak"
	Behind func() bool                   // sound has come that hearing hasn't heard yet
	Config Config

	mu        sync.Mutex
	chat      string // talk is on in it; "" while off
	turn      Turn
	over      *time.Timer // ends the turn once the person has finished
	writing   bool        // a reply in the chat is being written
	aloud     bool        // the reply being written is spoken
	reply     string      // what is written of it and not yet spoken
	cutOff    bool        // the person cut the reply off: the rest of it is what they missed
	missed    string      // what the person didn't hear of what was said, told with their next ask
	said      []said      // pieces handed to the app since the last "hush"
	quietFrom time.Time   // when xenon's voice, and its echo, end or ended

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
	t.hush(false)
	t.Tell("talk", map[string]any{"chat": t.chat, "on": false})
	t.chat, t.turn = "", Turn{}
	t.writing, t.reply, t.cutOff, t.missed = false, "", false, ""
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

// Listens says whether hearing listens now: while talk is on. A mic that
// doesn't cancel echo is deaf while the device voice, or its echo, may be
// heard; the natural voice's own words are told apart by Turn.
func (t *Talk) Listens(cancelsEcho bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.chat != "" && (cancelsEcho || t.voice != nil || !t.echoing())
}

// Heard takes a line speech to text heard, Done once it is finished. Words
// that cut in stop xenon, and the turn is asked once the person has
// finished.
func (t *Talk) Heard(h Heard) {
	t.mu.Lock()
	if t.chat == "" {
		t.mu.Unlock()
		return
	}
	now, speaking := time.Now(), t.echoing()
	var cut bool
	if h.Done {
		cut = t.turn.Heard(h.Words, speaking, now)
	} else {
		cut = t.turn.Hearing(h.Words, speaking, now)
	}
	if cut {
		t.hush(true)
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
	chat, stopFirst := t.chat, t.writing && t.cutOff
	ask = strings.TrimSpace(ask)
	stops := Stops(ask)
	if ask != "" && !stops {
		ask = t.prompt(ask)
	}
	t.mu.Unlock()
	switch {
	case ask == "" || chat == "":
	case stops:
		t.Hush()
		t.Stop(chat)
	default:
		if stopFirst {
			t.Stop(chat) // the reply they cut off, so their ask is answered now
		}
		if err := t.Ask(chat, ask); err != nil {
			t.Tell("talk", map[string]any{"chat": chat, "on": true, "why": err.Error()})
		}
	}
}

// prompt is the person's ask as it is asked, told what they missed of
// what xenon said and of a reply they cut off. t.mu is held.
func (t *Talk) prompt(ask string) string {
	missed := t.missed
	if t.cutOff {
		missed += " " + Speakable(t.reply)
	}
	t.missed, t.cutOff, t.reply = "", false, ""
	return Missed(missed, ask)
}
