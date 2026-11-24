package bind

import (
	"encoding/json"
	"testing"

	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/tools"
)

// app answers each "tool" event the way an app does, through Call("result").
type app struct {
	x     *Xenon
	reply func(name string) string
}

func (a *app) Event(topic, body string) {
	if topic != "tool" {
		return
	}
	var call struct{ ID, Name string }
	json.Unmarshal([]byte(body), &call)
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
	if _, err := tools.Server(tools.Device{Platform: network.Android, AppTools: []string{"device_state", "set_timer", "fly"}}); err == nil {
		t.Fatal("an unknown tool was accepted")
	}
}
