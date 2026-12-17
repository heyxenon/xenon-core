package bind

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/voice"
)

// A turn heard in talk mode is asked in its chat as a typed one is, and
// the reply is spoken in the device voice.
func TestTalkAsksAndSpeaks(t *testing.T) {
	x, app, dir := onThisDevice(t)
	call(t, x, "start_model", "{}")
	becomes(t, app, "")
	calls(t, dir, "chat", "save")
	call(t, x, "hearing", `{"anyone":true}`)
	call(t, x, "talk", `{"chat":"c1","on":true}`)
	x.hearing.talk.Heard(voice.Heard{Words: "what's the weather", Done: true})
	select {
	case said := <-app.spoke:
		if said != "hi" {
			t.Fatalf("talk said %q, want the reply, hi", said)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("talk said nothing in 10 s")
	}
	if history := call(t, x, "history", `{"chat":"c1"}`); !strings.Contains(history, "what's the weather") {
		t.Fatalf("the chat holds %s", history)
	}
}

// A recording that isn't there says so; with the owner check on, the wake
// word and talk wait for the owner's voice to be taught; and the app tells hearing
// whether the wake word is on, the chat on screen, whether its mic cancels
// echo, and whether anyone's voice is answered.
func TestHearingCalls(t *testing.T) {
	x, _, _ := onThisDevice(t)
	failsWith(t, x, "hear_file", `{"path":"nowhere.wav"}`, "voice.cant_play")
	failsWith(t, x, "hearing", `{"wake":true}`, "voice.teach_first")
	failsWith(t, x, "talk", `{"chat":"c1","on":true}`, "voice.teach_first")
	if x.hearing.natural {
		t.Fatal("xenon speaks in the natural voice before the app turns it on")
	}
	call(t, x, "hearing", `{"wake":true,"chat":"c1","cancelsEcho":true,"anyone":true,"natural":true}`)
	if h := x.hearing; !h.wake || h.chat != "c1" || !h.cancelsEcho || !h.anyone || !h.natural {
		t.Fatalf("hearing has the wake word %v in %q, echo cancelled %v, anyone %v, natural %v", h.wake, h.chat, h.cancelsEcho, h.anyone, h.natural)
	}
}

// Replies are spoken in the device voice, and while the natural voice gets
// ready; once it is on and ready, in the natural voice; once it is off
// again, its llama-server ends, and the device voice speaks.
func TestNaturalVoiceOption(t *testing.T) {
	x, app, dir := onThisDevice(t)
	for _, p := range x.voice.NaturalVoice.Model.Parts() { // downloaded, as their size says
		_ = os.MkdirAll(filepath.Dir(p.Path(dir)), 0o700)
		_ = os.WriteFile(p.Path(dir), nil, 0o600)
		_ = os.Truncate(p.Path(dir), p.Size)
	}
	h := x.hearing
	h.mu.Lock()
	h.ears = &voice.Ears{} // hearing is ready
	h.mu.Unlock()
	call(t, x, "hearing", `{"anyone":true}`)
	call(t, x, "talk", `{"chat":"c1","on":true}`)
	if said := says(t, x, app); said != "speak" {
		t.Fatalf("a reply was said with %s by default, want the device voice", said)
	}
	call(t, x, "hearing", `{"anyone":true,"natural":true}`)
	if said := says(t, x, app); said != "speak" {
		t.Fatalf("a reply was said with %s while the natural voice got ready, want the device voice", said)
	}
	for end := time.Now().Add(10 * time.Second); says(t, x, app) != "speech"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the natural voice never spoke")
		}
	}
	call(t, x, "hearing", `{"anyone":true}`)
	h.mu.Lock()
	ended := h.voiceEnded
	h.mu.Unlock()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the natural voice's llama-server didn't end")
	}
	if said := says(t, x, app); said != "speak" {
		t.Fatalf("a reply was said with %s once the natural voice was off, want the device voice", said)
	}
}

// A natural voice that doesn't start tells the app, which speaks in the
// device voice instead.
func TestNaturalVoiceFails(t *testing.T) {
	x, app, _ := onThisDevice(t)
	os.RemoveAll(x.libs) // no llama-server
	h := x.hearing
	h.mu.Lock()
	h.ears = &voice.Ears{} // hearing is ready
	h.mu.Unlock()
	call(t, x, "hearing", `{"anyone":true,"natural":true}`)
	for {
		select {
		case body := <-app.hearing:
			if strings.Contains(body, "voice.no_natural") {
				return
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the app wasn't told the natural voice failed")
		}
	}
}

// says has talk speak a reply in c1, and answers which voice spoke it:
// "speak", the device voice, or "speech", the natural one.
func says(t *testing.T, x *Xenon, app *modelApp) string {
	t.Helper()
	talk := x.hearing.talk
	talk.Hush() // the app's Played stays 0, so what was said before is still being heard
	for len(app.spoke)+len(app.speech) > 0 {
		select {
		case <-app.spoke:
		case <-app.speech:
		}
	}
	talk.Told("turn", []byte(`{"chat":"c1","state":"running"}`))
	talk.Told("step", []byte(`{"chat":"c1","parts":[{"text":"Hello there."}]}`))
	talk.Told("turn", []byte(`{"chat":"c1","state":"done"}`))
	select {
	case <-app.spoke:
		return "speak"
	case <-app.speech:
		return "speech"
	case <-time.After(10 * time.Second):
		t.Fatal("nothing was said in 10 s")
		return ""
	}
}

// failsWith makes the call name, which must fail with the word key.
func failsWith(t *testing.T, x *Xenon, name, args, key string) {
	t.Helper()
	_, err := x.Call(name, args)
	if err == nil || words.Of(err.Error()) == nil || words.Of(err.Error()).Key != key {
		t.Fatalf("%s %s failed with %v, want %s", name, args, err, key)
	}
}

// Teaching keeps the "Hey xenon"s, then the sentences read out, in
// owner.json, and the wake word turns on once all are taught.
func TestTeaching(t *testing.T) {
	x, _, dir := onThisDevice(t)
	h, c := x.hearing, x.voice.Owner
	call(t, x, "teach", `{"on":true}`)
	for range c.Phrases + 1 { // a phrase too many is not kept
		h.teachTake([]float32{1, 0}, false)
	}
	failsWith(t, x, "hearing", `{"wake":true}`, "voice.teach_first")
	for range c.Sentences {
		h.teachTake([]float32{0, 1}, true)
	}
	call(t, x, "teach", `{"on":false}`)
	call(t, x, "hearing", `{"wake":true}`)
	if body, _ := os.ReadFile(filepath.Join(dir, "owner.json")); string(body) != `{"phrase":[[1,0],[1,0],[1,0]],"sentence":[[0,1],[0,1]]}` {
		t.Fatalf("owner.json holds %s", body)
	}
}

// A hearing failure shows as a word without the error's paths: a full
// disk as its word, any other as the plain one.
func TestSaid(t *testing.T) {
	full := &fs.PathError{Op: "write", Path: "/var/x/model.part", Err: syscall.ENOSPC}
	if got := said(full, "voice.not_ready"); got.Key != "common.no_space" {
		t.Errorf("a full disk was told as %v, want common.no_space", got)
	}
	if got := said(errors.New("boom at /var/x"), "voice.not_ready"); got.Key != "voice.not_ready" || len(got.Args) != 0 {
		t.Errorf("another error was told as %v, want the plain voice.not_ready", got)
	}
}
