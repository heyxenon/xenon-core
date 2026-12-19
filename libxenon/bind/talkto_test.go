package bind

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/bind/bindtest"
	"github.com/heyxenon/xenon-core/libxenon/internal/nettest"
	"github.com/heyxenon/xenon-core/libxenon/voice"
)

// callerApp is the app of a device that talks to another, which writes down
// what it is told and plays.
type callerApp struct {
	bindtest.Host
	events chan [2]string // topic, body
	speech chan int       // bytes of the natural voice's sound
	heard  chan time.Time // when each finished line was heard
	played atomic.Int64
}

func (a *callerApp) Event(topic, body string) {
	a.events <- [2]string{topic, body}
	if topic == "heard" && strings.Contains(body, `"done":true`) {
		a.heard <- time.Now()
	}
}
func (a *callerApp) Speech(pcm []byte) { a.speech <- len(pcm) }
func (a *callerApp) Played() int64     { return a.played.Load() }

func (a *callerApp) heardAt() <-chan time.Time { return a.heard }

// told waits for the app to be told topic, with a body that has want in it.
func (a *callerApp) told(t *testing.T, topic, want string) {
	t.Helper()
	for timeout := time.After(10 * time.Second); ; {
		select {
		case e := <-a.events:
			if e[0] == topic && strings.Contains(e[1], want) {
				return
			}
		case <-timeout:
			t.Fatalf("the app was never told %s with %q", topic, want)
		}
	}
}

// aPhone is a device whose chats are answered by mac, linked to mac by link.
func aPhone(t *testing.T) (*Xenon, *callerApp) {
	app := &callerApp{events: make(chan [2]string, 1000), speech: make(chan int, 100), heard: make(chan time.Time, 100)}
	settings, _ := json.Marshal(device{Dir: t.TempDir(), Files: t.TempDir(), Zone: "UTC", Model: whoAnswers{ThinkOn: "mac"}})
	x, err := New(string(settings), app)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Stop)
	return x, app
}

// What the person says to a phone is heard by the mac, which asks it and speaks
// the reply on the phone: its events, its sound, a hush, and the loss of the
// mac all reach the phone, and the mac's own app hears none of it.
func TestTalkToAnotherDevice(t *testing.T) {
	mac, macApp, dir := onThisDevice(t)
	call(t, mac, "start_model", "{}")
	becomes(t, macApp, "")
	calls(t, dir, "chat", "save")
	phone, phoneApp := aPhone(t)
	phoneEnd, macEnd := nettest.NewLoop(t, "phone", "mac")
	phone.hearing.join(phoneEnd)
	mac.hearing.join(macEnd)

	call(t, phone, "hearing", `{"anyone":true}`)
	call(t, phone, "talk", `{"chat":"c1","on":true}`)
	phoneApp.told(t, "talk", `"on":true`)
	if mac.hearing.guest.Load() == nil || phone.hearing.talk.On() != "" {
		t.Fatal("the mac doesn't hear the phone, or the phone hears itself")
	}

	mac.hearing.heard(voice.Heard{Words: "what's the weather"})
	phoneApp.told(t, "heard", "what's the weather")
	mac.hearing.heard(voice.Heard{Words: "what's the weather", Done: true})
	phoneApp.told(t, "speak", "hi")
	if len(macApp.spoke) > 0 {
		t.Fatal("the mac's own app was told to speak the reply")
	}
	mac.hearing.speech([]byte{1, 2, 3, 4})
	select {
	case n := <-phoneApp.speech:
		if n != 4 {
			t.Fatalf("the phone was handed %d bytes of voice, want 4", n)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the natural voice's sound never reached the phone")
	}

	_, _ = phone.Call("stop", `{"chat":"c1"}`)
	phoneApp.told(t, "hush", "")

	phoneEnd.Cut()
	phoneApp.told(t, "hearing", "voice.peer_lost")
	if mac.hearing.guest.Load() != nil || mac.hearing.talk.On() != "" {
		t.Fatal("the mac still listens to a phone it lost")
	}
}

// A mac talking to its own person turns a phone away, in a word.
func TestTalkToABusyDevice(t *testing.T) {
	mac, _, _ := onThisDevice(t)
	phone, phoneApp := aPhone(t)
	phoneEnd, macEnd := nettest.NewLoop(t, "phone", "mac")
	phone.hearing.join(phoneEnd)
	mac.hearing.join(macEnd)
	call(t, mac, "hearing", `{"anyone":true}`)
	call(t, mac, "talk", `{"chat":"mine","on":true}`)
	call(t, phone, "hearing", `{"anyone":true}`)
	call(t, phone, "talk", `{"chat":"c1","on":true}`)
	phoneApp.told(t, "hearing", "voice.peer_busy")
	phoneApp.told(t, "talk", `"on":false`)
	if phone.hearing.caller.On() {
		t.Fatal("the phone keeps sending to a mac that turned it away")
	}
}

// desktopApp is a computer's app, whose mic Go opens, through echo cancelling.
type desktopApp struct{ *callerApp }

func (desktopApp) Listen(func(pcm []byte)) (stop func(), cancelsEcho bool, err error) {
	return func() {}, true, nil
}

// A computer that talks to another opens its mic first, so the other device
// knows the echo is cancelled and hears the person over its voice.
func TestTalkFromAComputerCancelsEcho(t *testing.T) {
	mac, _, _ := onThisDevice(t)
	app := &callerApp{events: make(chan [2]string, 1000), speech: make(chan int, 100), heard: make(chan time.Time, 100)}
	settings, _ := json.Marshal(device{Dir: t.TempDir(), Files: t.TempDir(), Zone: "UTC", Model: whoAnswers{ThinkOn: "mac"}})
	computer, err := New(string(settings), desktopApp{app})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(computer.Stop)
	computerEnd, macEnd := nettest.NewLoop(t, "computer", "mac")
	computer.hearing.join(computerEnd)
	mac.hearing.join(macEnd)
	call(t, computer, "hearing", `{"anyone":true}`)
	call(t, computer, "talk", `{"chat":"c1","on":true}`)
	app.told(t, "talk", `"on":true`)
	if g := mac.hearing.guest.Load(); g == nil || !g.CancelsEcho {
		t.Fatal("the mac was not told the computer cancels the echo")
	}
}
