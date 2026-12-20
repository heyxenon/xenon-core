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
// then requests, each with an id that its reply carries, frames of this
// device's screen, which get no reply, and the end of each Bluetooth op Go
// asked for, with that op's id and why it failed, if it did:
//
//	{"id":1,"func":"start"}
//	{"id":2,"func":"call","name":"models","args":"{}"}
//	{"id":3,"func":"setPresses","on":true}
//	{"func":"shareFrame","data":"<base64>","micros":1234}
//	{"id":7,"func":"radioDone","error":"…"}
//
// It writes one JSON object per line to stdout, which the app reads, in any order: the reply to
// the settings (id 0), a reply to each request, events, among them open_url
// with a page for the app to open in the browser, inputs to press on
// this device, in the order they come, frames of the screens this device
// watches, and Bluetooth ops for the app to do, a control.Op as JSON each:
//
//	{"id":2,"body":"[…]"}
//	{"id":2,"error":"…"}
//	{"topic":"peers","body":"[…]"}
//	{"press":"{\"text\":\"hi\"}"}
//	{"frame":"s26","data":"<base64>"}
//	{"radio":"{\"do\":\"link\",…}","id":7}
//
// Frames are H.264 in Annex B, base64 in data, as package bind's ShareFrame
// and Host.Frame take them.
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
	"path/filepath"
	"sync"

	"github.com/heyxenon/xenon-core/libxenon/bind"
	"github.com/heyxenon/xenon-core/libxenon/internal/desktop"
)

type request struct {
	ID     int64  `json:"id"`
	Func   string `json:"func"`   // "start", "call", "setPresses", "shareFrame" or "radioDone"
	Name   string `json:"name"`   // the call's name
	Args   string `json:"args"`   // the call's JSON
	On     bool   `json:"on"`     // setPresses's
	Data   []byte `json:"data"`   // shareFrame's frame
	Micros int64  `json:"micros"` // when shareFrame's frame was captured
	Error  string `json:"error"`  // why radioDone's op failed, or ""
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

type radio struct {
	Op string `json:"radio"`
	ID int64  `json:"id"`
}

// errAppGone fails the Bluetooth ops the app can no longer answer.
var errAppGone = errors.New("xenon's app has stopped")

func main() {
	// stdout carries only messages for the app; fmt.Print and the like
	// go to stderr.
	a := &app{out: json.NewEncoder(os.Stdout), radios: map[int64]chan error{}}
	os.Stdout = os.Stderr

	in := json.NewDecoder(os.Stdin)
	var settings json.RawMessage
	if err := in.Decode(&settings); err != nil {
		return // no settings: the app sees stdout close
	}
	a.Dir = appFolder(settings)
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
		if r.Func == "radioDone" {
			a.radioDone(r.ID, r.Error)
			continue
		}
		// Each request runs on its own: Start can take minutes, and calls
		// mustn't queue behind it.
		running.Go(func() { a.run(x, r) })
	}
	a.endRadios() // Stop lets go of Bluetooth, which the app now can't answer
	x.Stop()
	running.Wait() // a Start that Stop ended still replies
}

// appFolder is the app's own folder, which holds the network's folder that
// the settings name.
func appFolder(settings json.RawMessage) string {
	var network struct {
		Dir string `json:"dir"`
	}
	_ = json.Unmarshal(settings, &network)
	return filepath.Dir(network.Dir)
}

// app is the desktop app at the other end of stdout. It hears from many
// goroutines, so they write one message at a time.
type app struct {
	desktop.Host
	mu  sync.Mutex
	out *json.Encoder

	radioMu   sync.Mutex
	radios    map[int64]chan error // the ops the app is doing, by id; nil once it can't answer
	lastRadio int64
}

func (a *app) Event(topic, body string) {
	a.Told(topic, body) // the speaker is Go's here
	a.send(event{topic, body})
}

// OpenURL has the app open url, as only a program with a window can hand the
// browser the front; one Go starts opens behind the app's window.
func (a *app) OpenURL(url string) error {
	body, err := json.Marshal(struct {
		URL string `json:"url"`
	}{url})
	if err != nil {
		return err
	}
	a.send(event{"open_url", string(body)})
	return nil
}

// Radio has the app's Bluetooth do op and waits until the app says it's done.
func (a *app) Radio(op string) error {
	done := make(chan error, 1)
	a.radioMu.Lock()
	if a.radios == nil {
		a.radioMu.Unlock()
		return errAppGone
	}
	a.lastRadio++
	id := a.lastRadio
	a.radios[id] = done
	a.radioMu.Unlock()
	a.send(radio{op, id})
	return <-done
}

// radioDone ends the op with id, which failed when why isn't "".
func (a *app) radioDone(id int64, why string) {
	a.radioMu.Lock()
	done := a.radios[id]
	delete(a.radios, id)
	a.radioMu.Unlock()
	if done == nil {
		return
	}
	var err error
	if why != "" {
		err = errors.New(why)
	}
	done <- err
}

// endRadios fails the ops still waiting and every later one.
func (a *app) endRadios() {
	a.radioMu.Lock()
	defer a.radioMu.Unlock()
	for _, done := range a.radios {
		done <- errAppGone
	}
	a.radios = nil
}

// Press hands input to the app and returns before it is pressed.
func (a *app) Press(input string) error {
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
	_ = a.out.Encode(message)
}
