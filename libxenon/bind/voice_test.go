package bind

import (
	"strings"
	"testing"
	"time"

	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/voice"
)

// A turn heard in talk mode is asked in its chat as a typed one is, and
// the reply is spoken in the device voice.
func TestTalkAsksAndSpeaks(t *testing.T) {
	x, app, dir := onThisDevice(t)
	call(t, x, "start_model", "{}")
	becomes(t, app, "")
	calls(t, dir, "chat", "save")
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

// A recording that isn't there says so, and the app tells hearing whether
// the wake word is on, the chat on screen, and whether its mic cancels echo.
func TestHearingCalls(t *testing.T) {
	x, _, _ := onThisDevice(t)
	failsWith(t, x, "hear_file", `{"path":"nowhere.wav"}`, "voice.cant_play")
	call(t, x, "hearing", `{"wake":true,"chat":"c1","cancelsEcho":true}`)
	if h := x.hearing; !h.wake || h.chat != "c1" || !h.cancelsEcho {
		t.Fatalf("hearing has the wake word %v in %q, echo cancelled %v", h.wake, h.chat, h.cancelsEcho)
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
