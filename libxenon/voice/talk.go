package voice

import (
	"context"
	"crypto/rand"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Talk is talk mode in one chat: it hears the person's turn out, asks it in
// the chat as typing does, and speaks the reply as it is written (reply.go):
// in the device's own voice, or in the natural voice while the person has it
// on and it is ready. The mic button or "Hey xenon" starts it; a wake's talk ends once
// nothing has happened for a while. Only the owner's turns are asked. With
// the model on this device, the person's words are read into it as they
// talk (ahead.go). The person cuts in by talking over it, and their next ask
// is told what they missed.
type Talk struct {
	Ask    func(chat, text string) error // asks text in chat, as the composer's send does
	Stop   func(chat string)             // stops chat's turn, as its Stop button does
	Tell   func(topic string, v any)     // tells the app "talk", "speak", "hush" and "speaking"
	Speech func(pcm []byte)              // plays the natural voice's sound, in order with "speak" and "hush"
	Played func() int64                  // what the app played since the last "hush": samples of Speech, characters of "speak"
	Behind func() bool                   // sound has come that hearing hasn't heard yet
	Owns   func(sound []float32) bool    // a turn's sound, from its wake phrase, is the owner's voice; nil: anyone's is
	Ahead  func() *Ahead                 // the model on this device, while it answers this device's chats, or nil
	Config Config

	mu        sync.Mutex
	chat      string    // talk is on in it; "" while off
	byWake    bool      // a wake turned talk on, so it ends after FollowUpSeconds with nothing said, written or spoken
	idle      time.Time // since then nothing was said, written or spoken
	strip     bool      // the words heard next may start with the wake word
	turn      Turn
	sound     []float32   // the turn's, from its wake phrase, for Owns
	over      *time.Timer // ends the turn once the person has finished
	writing   bool        // a reply in the chat is being written
	aloud     bool        // the reply being written is spoken
	reply     string      // what is written of it and not yet spoken
	cutOff    bool        // the person cut the reply off: the rest of it is what they missed
	missed    string      // what the person didn't hear of what was said, told with their next ask
	said      []said      // pieces handed to the app since the last "hush"
	quietFrom time.Time   // when xenon's voice, and its echo, end or ended
	spoke     bool        // the app was told "speaking" on

	ahead   *Ahead // the model the turn is read into
	reading bool   // readAhead runs
	want    string // the turn so far, as it would be asked, to read next
	read    string // what the model has read
	pause   bool   // the person paused after want: draft it once it is read
	drafted string // what was drafted last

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
	t.start(chat, false)
}

// start turns talk on in chat, or a new chat for "", by a wake or not. t.mu
// is held.
func (t *Talk) start(chat string, byWake bool) {
	if chat == "" {
		chat = rand.Text() // named here, so the event "talk" can name it
	}
	if t.chat == "" {
		t.turn = NewTurn(t.Config)
	}
	t.chat, t.byWake, t.idle = chat, byWake, time.Now()
	t.Tell("talk", map[string]any{"chat": chat, "on": true})
}

// off ends talk. t.mu is held.
func (t *Talk) off() {
	if t.chat == "" {
		return
	}
	t.hush(false)
	t.Tell("talk", map[string]any{"chat": t.chat, "on": false})
	t.chat, t.turn, t.sound, t.byWake, t.strip = "", Turn{}, nil, false, false
	t.writing, t.reply, t.cutOff, t.missed = false, "", false, ""
	t.want, t.read, t.drafted = "", "", ""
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

// Woke turns talk on in chat for "Hey xenon", phrase its sound, unless it
// is on already, cutting in on what xenon says; the words heard next lose
// the wake word. It returns the chat talk is on in.
func (t *Talk) Woke(chat string, phrase []float32) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.speaking() {
		t.hush(true)
	}
	if t.chat == "" {
		t.start(chat, true)
	}
	t.strip, t.idle, t.sound = true, time.Now(), append(t.sound, phrase...)
	return t.chat
}

// Overlaps says whether a wake phrase that began ago overlaps xenon's own
// voice, or its echo: then it is xenon heard back, not the person.
func (t *Talk) Overlaps(ago time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.echoing() || !time.Now().Add(-ago).After(t.quietFrom)
}

// Tick runs with each sound the mic hands over, the clock of a wake's talk:
// it ends that talk after FollowUpSeconds with nothing said, written or
// spoken; while the system silences the mic, as for a call, it waits for the
// sound to come back. It says whether hearing listens now: while talk is on,
// but a mic that doesn't cancel echo is deaf while the device voice, or its
// echo, may be heard; the natural voice's own words are told apart by Turn.
func (t *Talk) Tick(cancelsEcho bool) (listen bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	if t.speaking() || t.writing || t.turn.Said() != "" || t.turn.Speaking() {
		t.idle = now
	}
	if t.byWake && now.Sub(t.idle) >= seconds(t.Config.FollowUpSeconds) {
		t.off()
	}
	return t.chat != "" && (cancelsEcho || t.voice != nil || !t.echoing())
}

// wakeWord is "Hey xenon" at the start of the words heard right after it,
// as speech to text spells it: listening starts at the detector's fire,
// which may be before the phrase ends.
var wakeWord = regexp.MustCompile(`(?i)^\W*(hey\W+)?(xenon|zenon|non)\b\W*`)

// Heard takes a line speech to text heard, Done once it is finished. Words
// that cut in stop xenon, each finished line is read ahead, and the turn is
// asked once the person has finished.
func (t *Talk) Heard(h Heard) {
	var ahead *Ahead
	if t.Ahead != nil {
		ahead = t.Ahead() // before t.mu: it takes the model's locks
	}
	t.mu.Lock()
	if t.chat == "" {
		t.mu.Unlock()
		return
	}
	if t.strip {
		h.Words = wakeWord.ReplaceAllString(h.Words, "")
		t.strip = !h.Done
	}
	now, speaking := time.Now(), t.echoing()
	var cut bool
	if h.Done {
		if !t.turn.own(h.Words, now) { // xenon's voice heard back isn't the owner's
			t.sound = append(t.sound, h.Sound...)
		}
		cut = t.turn.Heard(h.Words, speaking, now)
	} else {
		cut = t.turn.Hearing(h.Words, speaking, now)
	}
	if cut {
		t.hush(true)
	}
	if ahead != t.ahead {
		t.ahead, t.read, t.drafted = ahead, "", "" // another model, which has read nothing
	}
	if said := t.turn.Said(); h.Done && said != "" && ahead != nil {
		t.want, t.pause = t.prompt(said), !speaking
		if !t.reading {
			t.reading = true
			go t.readAhead()
		}
	}
	t.mu.Unlock()
	t.end()
}

// readAhead has the model read the turn so far, one read at a time, the
// newest words next, and drafts the reply once the words of a pause are
// read. Each is only a head start, so one that fails is let go.
func (t *Talk) readAhead() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for t.ahead != nil && t.want != "" {
		a, chat, want := t.ahead, t.chat, t.want
		if want != t.read {
			t.mu.Unlock()
			a.Read(context.Background(), chat, want)
			t.mu.Lock()
			if t.ahead == a { // not another model meanwhile, which has read nothing
				t.read = want
			}
			continue
		}
		if !t.pause || t.drafted == want {
			break
		}
		t.drafted = want
		t.mu.Unlock()
		a.Draft(context.Background(), chat, want)
		t.mu.Lock()
	}
	t.reading = false
}

// end asks the turn if the person has finished, or waits for them; not
// while hearing is behind the mic, as the words after a pause may be
// waiting there. A turn that isn't the owner's is dropped; "stop" is never
// checked.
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
	chat, stopFirst, sound := t.chat, t.writing && t.cutOff, t.sound
	if ask = strings.TrimSpace(ask); ask != "" {
		t.sound = nil
	}
	stops := Stops(ask)
	if ask != "" && !stops {
		ask = t.prompt(ask)
		t.missed, t.cutOff, t.reply = "", false, ""
		t.want, t.read, t.drafted = "", "", ""
	}
	t.mu.Unlock()
	switch {
	case ask == "" || chat == "":
	case stops:
		t.Hush()
		t.Stop(chat)
	case t.Owns != nil && !t.Owns(sound):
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
	return Missed(missed, ask)
}
