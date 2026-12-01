package bind

import (
	"strings"
	"testing"
	"time"

	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/voice"
)

// A turn heard in talk mode is asked in its chat as a typed one is.
func TestTalkAsks(t *testing.T) {
	x, app, dir := onThisDevice(t)
	call(t, x, "start_model", "{}")
	becomes(t, app, "")
	calls(t, dir, "chat", "save")
	call(t, x, "talk", `{"chat":"c1","on":true}`)
	x.hearing.talk.Heard(voice.Heard{Words: "what's the weather", Done: true})
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if history := call(t, x, "history", `{"chat":"c1"}`); strings.Contains(history, "what's the weather") {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the turn wasn't asked in 10 s")
		}
	}
}

// A recording that isn't there says so.
func TestHearingCalls(t *testing.T) {
	x, _, _ := onThisDevice(t)
	failsWith(t, x, "hear_file", `{"path":"nowhere.wav"}`, "voice.cant_play")
}

// failsWith makes the call name, which must fail with the word key.
func failsWith(t *testing.T, x *Xenon, name, args, key string) {
	t.Helper()
	_, err := x.Call(name, args)
	if err == nil || words.Of(err.Error()) == nil || words.Of(err.Error()).Key != key {
		t.Fatalf("%s %s failed with %v, want %s", name, args, err, key)
	}
}
