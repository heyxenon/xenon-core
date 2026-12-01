package voice

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// app is talk's app and its speaker: it keeps what it was told and asked,
// and has heard what played says of what was said.
type app struct {
	mu     sync.Mutex
	events []string // "topic body"
	asked  []string // "chat: text"
	stops  int
	speech int64 // samples of Speech
	played int64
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

func (a *app) Speech(pcm []byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.speech += int64(len(pcm) / 4)
}

func (a *app) Played() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.played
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

// waits are the settings these tests count on: a turn is over after a
// second, or 8 s for an open line, and a reply's first words are spoken early.
var waits = Config{TurnOverSeconds: 1, LineOpenSeconds: 8, BehindSeconds: 0.1, EarlyClauseLetters: 12, EarlyWords: 8}

func newTalk(a *app) *Talk {
	return &Talk{Ask: a.ask, Stop: a.stop, Tell: a.tell, Speech: a.Speech, Played: a.Played, Config: waits}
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

// "Stop" said as a whole turn stops the chat's turn and hushes, instead of
// being asked.
func TestTalkStops(t *testing.T) {
	a := &app{}
	talk := newTalk(a)
	talk.Set("c1", true)
	talk.Heard(Heard{Words: "Stop.", Done: true})
	waitFor(t, "the stop", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.stops == 1 })
	if asked, hushes := a.asks(), a.told("hush"); len(asked) != 0 || len(hushes) != 1 {
		t.Fatalf("asked %q, hushed %d times", asked, len(hushes))
	}
}

// The reply is spoken in the device voice as it is written, without its
// thoughts or markdown: first sentence by sentence while hearing waits, and
// talk hears again once the person has heard it all.
func TestTalkSpeaks(t *testing.T) {
	a := &app{}
	talk := newTalk(a)
	talk.Set("c1", true)
	talk.Told("turn", []byte(`{"chat":"c1","state":"running"}`))
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":"thinking","thought":true},{"text":"Sure. The weather in **Paris** is sunny and warm today. "}]}`))
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":"Tomorrow brings"}]}`))
	talk.Told("step", []byte(`{"chat":"c2","parts":[{"text":"Another chat."}]}`))
	talk.Told("turn", []byte(`{"chat":"c1","state":"done"}`))
	want := []string{`{"text":"Sure."}`, `{"text":"The weather in Paris is sunny and warm today."}`, `{"text":"Tomorrow brings"}`}
	if spoken := a.told("speak"); strings.Join(spoken, " ") != strings.Join(want, " ") {
		t.Fatalf("spoke %q, want %q", spoken, want)
	}
	if talk.Listens() {
		t.Fatal("talk listens while xenon speaks")
	}
	a.mu.Lock()
	a.played = int64(len("Sure.The weather in Paris is sunny and warm today.Tomorrow brings"))
	a.mu.Unlock()
	if !talk.Listens() {
		t.Fatal("talk doesn't listen once the reply was heard")
	}
}

// Hushed, the rest of the reply isn't spoken, and talk listens at once.
func TestTalkHushes(t *testing.T) {
	a := &app{}
	talk := newTalk(a)
	talk.Set("c1", true)
	talk.Told("turn", []byte(`{"chat":"c1","state":"running"}`))
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":"One. Two"}]}`))
	talk.Hush()
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":". Three."}]}`))
	talk.Told("turn", []byte(`{"chat":"c1","state":"done"}`))
	if spoken := a.told("speak"); len(spoken) != 1 || !talk.Listens() {
		t.Fatalf("spoke %q, and listens: %v", spoken, talk.Listens())
	}
}

// playedAll has the app have played all that was said.
func (a *app) playedAll(characters int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.played = characters + a.speech
}

// The natural voice speaks once it is ready, from the first piece after
// the device voice has been heard out, never cutting it off.
func TestTalkNaturalVoice(t *testing.T) {
	tts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(make([]byte, 4*SpeechRate/10)) // 0.1 s a piece
	}))
	defer tts.Close()
	a := &app{}
	talk := newTalk(a)
	talk.Set("c1", true)
	talk.Told("turn", []byte(`{"chat":"c1","state":"running"}`))
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":"Sure. "}]}`))
	talk.SetVoice(to(tts))
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":"Hello there. "}]}`))
	a.playedAll(int64(len("Sure.Hello there.")))
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":"How are you? "}]}`))
	talk.Told("turn", []byte(`{"chat":"c1","state":"done"}`))
	waitFor(t, "the natural voice", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.speech == SpeechRate/10 })
	if spoken, want := a.told("speak"), []string{`{"text":"Sure."}`, `{"text":"Hello there."}`}; strings.Join(spoken, " ") != strings.Join(want, " ") {
		t.Fatalf("the device voice spoke %q, want %q", spoken, want)
	}
	if talk.Listens() {
		t.Fatal("talk listens while the natural voice speaks")
	}
	a.playedAll(int64(len("Sure.Hello there.")))
	waitFor(t, "talk to listen once the natural voice was heard", talk.Listens)
}

// If the natural voice fails, the device voice says the piece, and the rest.
func TestTalkNaturalVoiceFails(t *testing.T) {
	tts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no voice", http.StatusInternalServerError)
	}))
	defer tts.Close()
	a := &app{}
	talk := newTalk(a)
	talk.Set("c1", true)
	talk.SetVoice(to(tts))
	talk.Told("turn", []byte(`{"chat":"c1","state":"running"}`))
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":"Sure. "}]}`))
	waitFor(t, "the device voice", func() bool { return len(a.told("speak")) == 1 })
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":"Hello there."}]}`))
	talk.Told("turn", []byte(`{"chat":"c1","state":"done"}`))
	if spoken, want := a.told("speak"), []string{`{"text":"Sure."}`, `{"text":"Hello there."}`}; strings.Join(spoken, " ") != strings.Join(want, " ") || a.speech != 0 {
		t.Fatalf("the device voice spoke %q, want %q; the natural voice %d samples", spoken, want, a.speech)
	}
}
