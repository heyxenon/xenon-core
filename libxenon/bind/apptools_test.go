package bind

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/bind/bindtest"
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/plugins"
)

// app answers each "tool" event the way an app does, through Call("result"),
// and notes each tool it was asked to run.
type app struct {
	bindtest.Host
	x     *Xenon
	reply func(name string) string
	asked sync.Map // the names of the tools it was asked to run
}

func (a *app) Event(topic, body string) {
	if topic != "tool" {
		return
	}
	var call struct{ ID, Name string }
	_ = json.Unmarshal([]byte(body), &call)
	a.asked.Store(call.Name, true)
	go func() { _, _ = a.x.Call("result", `{"id":"`+call.ID+`",`+a.reply(call.Name)+`}`) }()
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

// A notice the app couldn't show fails with the word that says how to turn
// notifications on, on this device's system.
func TestNoticeNotShown(t *testing.T) {
	shown := `"result":{"posted":true}`
	a := &app{reply: func(string) string { return shown }}
	x := &Xenon{host: a, platform: network.MacOS, toolCalls: map[string]chan toolResult{}}
	a.x = x
	if err := x.postNotice(t.Context(), plugins.Notice{Title: "Stand up"}); err != nil {
		t.Fatal(err)
	}
	shown = `"result":{"posted":false}`
	err := x.postNotice(t.Context(), plugins.Notice{Title: "Stand up"})
	if said := words.Of(fmt.Sprint(err)); said == nil || said.Key != "tools.notifications_off_macos" {
		t.Errorf("got %v; want the Mac's notifications_off word", err)
	}
}

// slowApp runs each tool before Event returns, as Android's app does, and
// takes longer than the caller waits.
type slowApp struct {
	bindtest.Host
	x *Xenon
}

func (a *slowApp) Event(topic, body string) {
	var call struct{ ID string }
	_ = json.Unmarshal([]byte(body), &call)
	time.Sleep(time.Second)
	_, _ = a.x.Call("result", `{"id":"`+call.ID+`","result":{}}`)
}

// The wait for an app tool ends soon after its context does, even while the
// app is still running the tool.
func TestAppToolDeadline(t *testing.T) {
	defer func(was time.Duration) { stopWait = was }(stopWait)
	stopWait = 100 * time.Millisecond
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
	bindtest.Host
	heard chan string // the topic and the call's id, e.g. "tool 7FQ2"
}

func (a *busyApp) Event(topic, body string) {
	var call struct{ ID string }
	_ = json.Unmarshal([]byte(body), &call)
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
