// Command xenon-stdio runs package bind in a process of its own, for the
// Linux desktop app:
//
//	./build.sh desktop
//
// The Linux app can't load the Go code as a library the way the Windows app
// does. A Go library turns on SA_ONSTACK for the signal handlers already in
// the process, because a handler can't run on a goroutine's small stack. The
// handler .NET uses to pause threads for its garbage collector then runs on
// the thread's small alternate signal stack instead, overflows it, and
// crashes the app. .NET doesn't support SA_ONSTACK yet
// (https://github.com/dotnet/runtime/issues/110368), and until it does its
// advice for Go is a separate process:
// https://learn.microsoft.com/dotnet/standard/native-interop/abi-support#golang
//
// The app writes one JSON object per line to stdin: the settings first,
// then requests, each with an id that its reply carries, and frames of this
// device's screen, which get no reply:
//
//	{"id":1,"func":"start"}
//	{"id":2,"func":"call","name":"models","args":"{}"}
//	{"id":3,"func":"setPresses","on":true}
//	{"func":"shareFrame","data":"<base64>","micros":1234}
//
// It reads one JSON object per line from stdout, in any order: the reply to
// the settings (id 0), a reply to each request, events, inputs to press on
// this device, in the order they come, and frames of the screens this device
// watches:
//
//	{"id":2,"body":"[…]"}
//	{"id":2,"error":"…"}
//	{"topic":"peers","body":"[…]"}
//	{"press":"{\"text\":\"hi\"}"}
//	{"frame":"s26","data":"<base64>"}
//
// Frames are H.264 in Annex B, base64 in data, as package bind's ShareFrame
// and Host.Frame take them. A desktop is never another device's Bluetooth
// keyboard, so Radio refuses.
//
// Closing stdin stops xenon and ends the process.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"sync"
	"sync/atomic"

	"github.com/heyxenon/xenon/libxenon/bind"
	"github.com/heyxenon/xenon/libxenon/internal/desktop"
)

type request struct {
	ID     int64  `json:"id"`
	Func   string `json:"func"`   // "start", "call", "setPresses" or "shareFrame"
	Name   string `json:"name"`   // the call's name
	Args   string `json:"args"`   // the call's JSON
	On     bool   `json:"on"`     // setPresses's
	Data   []byte `json:"data"`   // shareFrame's frame
	Micros int64  `json:"micros"` // when shareFrame's frame was captured
}

type reply struct {
	ID    int64  `json:"id"`
	Body  string `json:"body,omitempty"`
	Error string `json:"error,omitempty"`
}

type event struct {
	Topic string `json:"topic"`
	Body  string `json:"body"`
}

type press struct {
	Input string `json:"press"`
}

type frame struct {
	Device string `json:"frame"`
	Data   []byte `json:"data"`
}

func main() {
	// stdout carries only messages for the app; fmt.Print and the like
	// go to stderr.
	a := &app{out: json.NewEncoder(os.Stdout)}
	os.Stdout = os.Stderr

	in := json.NewDecoder(os.Stdin)
	var settings json.RawMessage
	if err := in.Decode(&settings); err != nil {
		return // no settings: the app sees stdout close
	}
	x, err := bind.New(string(settings), a)
	a.reply(0, "", err)
	if err != nil {
		return
	}
	var running sync.WaitGroup
	for {
		var r request
		if err := in.Decode(&r); err != nil {
			// EOF means the app closed stdin: it stopped xenon, quit or
			// died. Anything else is a line that isn't a request.
			if !errors.Is(err, io.EOF) {
				log.Printf("xenon-stdio: %v", err)
			}
			break
		}
		if r.Func == "shareFrame" {
			x.ShareFrame(r.Data, r.Micros) // here, so frames reach Go in order
			continue
		}
		// Each request runs on its own: Start can take minutes, and calls
		// mustn't queue behind it.
		running.Go(func() { a.run(x, r) })
	}
	x.Stop()
	running.Wait() // a Start that Stop ended still replies
}

// app is the desktop app at the other end of stdout. It hears from many
// goroutines, so they write one message at a time.
type app struct {
	desktop.Host
	mu      sync.Mutex
	out     *json.Encoder
	presses atomic.Bool // the app said it can press on this device
}

func (a *app) Event(topic, body string) {
	a.send(event{topic, body})
}

func (a *app) Radio(string) error {
	return errors.New("This device can't be a Bluetooth keyboard.")
}

// Press hands input to the app, once it said it can press here, and returns
// before it is pressed.
func (a *app) Press(input string) error {
	if !a.presses.Load() {
		return errors.New("xenon can't press on this device.")
	}
	a.send(press{input})
	return nil
}

func (a *app) Frame(device string, data []byte) {
	a.send(frame{device, data})
}

func (a *app) run(x *bind.Xenon, r request) {
	switch r.Func {
	case "start":
		a.reply(r.ID, "", x.Start())
	case "call":
		body, err := x.Call(r.Name, r.Args)
		a.reply(r.ID, body, err)
	case "setPresses":
		a.presses.Store(r.On)
		x.SetPresses(r.On)
		a.reply(r.ID, "", nil)
	default:
		a.reply(r.ID, "", fmt.Errorf("no func named %q", r.Func))
	}
}

func (a *app) reply(id int64, body string, err error) {
	r := reply{ID: id, Body: body}
	if err != nil {
		r.Error = err.Error()
	}
	a.send(r)
}

func (a *app) send(message any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	// If the app has gone, the broken pipe ends this process, as it does
	// any Go program whose stdout breaks.
	a.out.Encode(message)
}
