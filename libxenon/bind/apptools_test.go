package bind

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// noDevice is the rest of Host, which these tests don't use: they have no
// Bluetooth, nothing to press and no screens to watch.
type noDevice struct{}

func (noDevice) Radio(string) error   { return errors.New("no Bluetooth in tests") }
func (noDevice) Press(string) error   { return errors.New("nothing to press in tests") }
func (noDevice) Frame(string, []byte) {}

// app answers each "tool" event the way an app does, through Call("result"),
// and notes each tool it was asked to run.
type app struct {
	noDevice
	x     *Xenon
	reply func(name string) string
	asked sync.Map // the names of the tools it was asked to run
}

func (a *app) Event(topic, body string) {
	if topic != "tool" {
		return
	}
	var call struct{ ID, Name string }
	json.Unmarshal([]byte(body), &call)
	a.asked.Store(call.Name, true)
	go a.x.Call("result", `{"id":"`+call.ID+`",`+a.reply(call.Name)+`}`)
}

func TestAppToolRoundTrip(t *testing.T) {
	a := &app{reply: func(name string) string {
		if name == "set_timer" {
			return `"error":"no clock app"`
		}
		return `"result":{"battery":81}`
	}}
	x := &Xenon{host: a, toolCalls: map[string]chan toolResult{}}
	a.x = x

	got, err := x.runOnApp(t.Context(), "device_state", nil)
	if err != nil || got["battery"] != 81.0 {
		t.Fatalf("got %v, %v; want the app's result", got, err)
	}
	if _, err := x.runOnApp(t.Context(), "set_timer", map[string]any{"seconds": 60}); err == nil || err.Error() != "no clock app" {
		t.Fatalf("got %v; want the app's error", err)
	}
}

// slowApp runs each tool before Event returns, as Android's app does, and
// takes longer than the caller waits.
type slowApp struct {
	noDevice
	x *Xenon
}

func (a *slowApp) Event(topic, body string) {
	var call struct{ ID string }
	json.Unmarshal([]byte(body), &call)
	time.Sleep(time.Second)
	a.x.Call("result", `{"id":"`+call.ID+`","result":{}}`)
}

// The wait for an app tool ends when its context does, even while the app
// is still running the tool.
func TestAppToolDeadline(t *testing.T) {
	a := &slowApp{}
	x := &Xenon{host: a, toolCalls: map[string]chan toolResult{}}
	a.x = x
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := x.runOnApp(ctx, "do", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v; want the deadline", err)
	}
	if waited := time.Since(start); waited > 500*time.Millisecond {
		t.Errorf("waited %v for a 20ms deadline", waited)
	}
}

// busyApp never answers, and hands on each event it hears.
type busyApp struct {
	noDevice
	heard chan string // the topic and the call's id, e.g. "tool 7FQ2"
}

func (a *busyApp) Event(topic, body string) {
	var call struct{ ID string }
	json.Unmarshal([]byte(body), &call)
	a.heard <- topic + " " + call.ID
}

// Stopping the wait for an app tool tells the app to cancel that call.
func TestAppToolCancel(t *testing.T) {
	a := &busyApp{heard: make(chan string, 2)}
	x := &Xenon{host: a, toolCalls: map[string]chan toolResult{}}
	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan string, 1)
	go func() {
		started <- <-a.heard
		cancel()
	}()
	if _, err := x.runOnApp(ctx, "run_command", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v; want the cancel", err)
	}
	id := strings.TrimPrefix(<-started, "tool ")
	select {
	case got := <-a.heard:
		if got != "cancel_tool "+id {
			t.Fatalf("the app heard %q; want the cancel of %s", got, id)
		}
	case <-time.After(time.Second):
		t.Fatal("the app never heard cancel_tool")
	}
}
