package voice

import (
	"encoding/json"
	"fmt"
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
// second, or 8 s for an open line, a wake's talk after 5 s of nothing, a
// reply's first words are spoken early, two words cut in unless 70% of
// them are xenon's from the last 4 s, and a draft starts 8 tokens in slices
// of 0.1 s.
var waits = Config{TurnOverSeconds: 1, LineOpenSeconds: 8, BehindSeconds: 0.1, FollowUpSeconds: 5, EarlyClauseLetters: 12, EarlyWords: 8,
	CutInWords: 2, OwnWordsPercent: 70, OwnWordsSeconds: 4, DraftStartTokens: 8, DraftSliceSeconds: 0.1}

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
// a mic that doesn't cancel echo hears again once the person has heard it
// all, and the app is told xenon speaks until then.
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
	if talk.Tick(false) {
		t.Fatal("talk listens while xenon speaks")
	}
	a.mu.Lock()
	a.played = int64(len("Sure.The weather in Paris is sunny and warm today.Tomorrow brings"))
	a.mu.Unlock()
	if !talk.Tick(false) {
		t.Fatal("talk doesn't listen once the reply was heard")
	}
	if told := a.told("speaking"); strings.Join(told, " ") != `{"on":true} {"on":false}` {
		t.Fatalf("told speaking %q, want on, then off once all was heard", told)
	}
}

// Hushed, the rest of the reply isn't spoken, and talk listens, and stops
// speaking, at once.
func TestTalkHushes(t *testing.T) {
	a := &app{}
	talk := newTalk(a)
	talk.Set("c1", true)
	talk.Told("turn", []byte(`{"chat":"c1","state":"running"}`))
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":"One. Two"}]}`))
	talk.Hush()
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":". Three."}]}`))
	talk.Told("turn", []byte(`{"chat":"c1","state":"done"}`))
	if spoken := a.told("speak"); len(spoken) != 1 || !talk.Tick(false) {
		t.Fatalf("spoke %q, and listens: %v", spoken, talk.Tick(false))
	}
	if told := a.told("speaking"); strings.Join(told, " ") != `{"on":true} {"on":false}` {
		t.Fatalf("told speaking %q, want on, then off at the hush", told)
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
	if !speaking(talk) {
		t.Fatal("the natural voice's sound isn't waited for")
	}
	a.playedAll(int64(len("Sure.Hello there.")))
	waitFor(t, "the natural voice to be heard", func() bool { return !speaking(talk) })
}

// speaking says whether the person is still hearing what xenon said.
func speaking(talk *Talk) bool {
	talk.mu.Lock()
	defer talk.mu.Unlock()
	return talk.speaking()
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

// The reply is spoken as it is written; xenon's own words heard back don't
// stop it, two words of the person's do, and their next ask stops the reply
// and tells the model what they missed: the rest of what was said, and of
// what was still being written.
func TestTalkCutIn(t *testing.T) {
	a := &app{}
	talk := newTalk(a)
	talk.Set("c1", true)
	talk.Told("turn", []byte(`{"chat":"c1","state":"running"}`))
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":"thinking","thought":true},{"text":"Sure. The weather in Paris is sunny and warm today. "}]}`))
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":"Tomorrow brings rain."}]}`))
	if spoken := a.told("speak"); len(spoken) != 3 || spoken[0] != `{"text":"Sure."}` {
		t.Fatalf("spoke %q", spoken)
	}
	talk.Heard(Heard{Words: "the weather in paris is"})
	if hushes := a.told("hush"); len(hushes) != 0 {
		t.Fatal("xenon's own words heard back stopped it")
	}
	a.mu.Lock()
	a.played = int64(len("Sure. The weather")) // the device voice is that far along
	a.mu.Unlock()
	talk.Heard(Heard{Words: "hold on"})
	if hushes := a.told("hush"); len(hushes) != 1 {
		t.Fatal("two of the person's words didn't stop xenon")
	}
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":" And **wind**."}]}`))
	talk.Heard(Heard{Words: "hold on what about Rome", Done: true})
	waitFor(t, "the ask", func() bool { return len(a.asks()) > 0 })
	want := "c1: (I stopped you before I heard: \"in Paris is sunny and warm today. Tomorrow brings rain. And wind.\")\n\nhold on what about Rome"
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.asked[0] != want || a.stops != 1 {
		t.Fatalf("asked %q after %d stops, want %q after 1", a.asked[0], a.stops, want)
	}
}

// A mic that cancels echo hears the person over xenon's voice. One that
// doesn't is deaf while the device voice, or its echo just after, may be
// heard, but hears over the natural voice, whose own words Turn tells apart.
func TestTalkListensOverItsVoice(t *testing.T) {
	tts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(make([]byte, 4*SpeechRate/10))
	}))
	defer tts.Close()
	a := &app{}
	talk := newTalk(a)
	talk.Config.EchoTailSeconds = 0.2
	talk.Set("c1", true)
	talk.Told("turn", []byte(`{"chat":"c1","state":"running"}`))
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":"Sure. "}]}`))
	if !talk.Tick(true) || talk.Tick(false) {
		t.Fatal("over the device voice, only a mic that cancels echo listens")
	}
	a.playedAll(int64(len("Sure.")))
	if talk.Tick(false) {
		t.Fatal("a mic that doesn't cancel echo listens before the echo ends")
	}
	waitFor(t, "the echo to end", func() bool { return talk.Tick(false) })
	talk.SetVoice(to(tts))
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":"Hello there. "}]}`))
	if !speaking(talk) || !talk.Tick(false) {
		t.Fatal("over the natural voice, a mic that doesn't cancel echo doesn't listen")
	}
}

// "Hey xenon" turns talk on in a new chat, the words after it lose the wake
// word, and the talk ends after FollowUpSeconds with nothing said, written
// or spoken.
func TestTalkByWake(t *testing.T) {
	a := &app{}
	talk := newTalk(a)
	chat := talk.Woke("", nil)
	if chat == "" || talk.On() != chat {
		t.Fatalf("a wake turned talk on in %q", talk.On())
	}
	talk.Heard(Heard{Words: "Xenon, what time is it", Done: true})
	waitFor(t, "the ask", func() bool { return len(a.asks()) > 0 })
	if asked := a.asks(); asked[0] != chat+": what time is it" {
		t.Fatalf("asked %q", asked[0])
	}
	if !talk.Tick(true) {
		t.Fatal("talk a wake turned on ended at once")
	}
	talk.mu.Lock()
	talk.idle = time.Now().Add(-seconds(waits.FollowUpSeconds))
	talk.mu.Unlock()
	if talk.Tick(true) || talk.On() != "" {
		t.Fatal("talk a wake turned on didn't end after FollowUpSeconds")
	}
	if ends := a.told("talk"); ends[len(ends)-1] != `{"chat":"`+chat+`","on":false}` {
		t.Fatalf("talk events %q", ends)
	}
}

// A wake phrase said over xenon's voice, or its echo just after, is xenon
// heard back; one said after the echo ended is the person.
func TestWakeOverItsVoice(t *testing.T) {
	a := &app{}
	talk := newTalk(a)
	talk.Config.EchoTailSeconds = 0.2
	talk.Set("c1", true)
	talk.Told("turn", []byte(`{"chat":"c1","state":"running"}`))
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":"Sure. "}]}`))
	if !talk.Overlaps(time.Second) {
		t.Fatal("a wake while xenon speaks isn't its echo")
	}
	a.playedAll(int64(len("Sure.")))
	if !talk.Overlaps(0) {
		t.Fatal("a wake in xenon's echo isn't its echo")
	}
	waitFor(t, "the echo to end", func() bool { return !talk.Overlaps(0) })
}

// Only the owner's turns are asked: each is checked on its sound from its
// wake phrase, and one that isn't the owner's is dropped.
func TestTalkAsksOnlyTheOwner(t *testing.T) {
	a := &app{}
	talk := newTalk(a)
	checked := make(chan string, 2)
	talk.Owns = func(sound []float32) bool {
		checked <- fmt.Sprint(sound)
		return sound[0] == 1
	}
	chat := talk.Woke("", []float32{2})
	talk.Heard(Heard{Words: "read my messages", Done: true, Sound: []float32{3}})
	if got := <-checked; got != "[2 3]" {
		t.Fatalf("checked %s, want the turn's sound from its wake phrase", got)
	}
	talk.Woke(chat, []float32{1})
	talk.Heard(Heard{Words: "what time is it", Done: true, Sound: []float32{4}})
	if got := <-checked; got != "[1 4]" {
		t.Fatalf("checked %s, want the next turn's sound only", got)
	}
	waitFor(t, "the ask", func() bool { return len(a.asks()) > 0 })
	if asked := a.asks(); len(asked) != 1 || asked[0] != chat+": what time is it" {
		t.Fatalf("asked %q", asked)
	}
}
