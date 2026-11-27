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
// The app writes one JSON value per line to stdin: the settings first, then
// requests:
//
//	{"id":1,"func":"start"}
//	{"id":2,"func":"call","name":"models","args":"{}"}
//
// It reads one JSON value per line from stdout: the reply to the settings
// (id 0), a reply to each request, and events, in any order:
//
//	{"id":2,"body":"[…]"}
//	{"id":2,"error":"…"}
//	{"topic":"peers","body":"[…]"}
//
// Bluetooth, pressing and watched screens' frames don't cross yet: the
// desktop app has none of them, on Windows either (cmd/xenon-c).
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

	"github.com/heyxenon/xenon/libxenon/bind"
)

type request struct {
	ID   int64  `json:"id"`
	Func string `json:"func"` // "start" or "call"
	Name string `json:"name"` // the call's name
	Args string `json:"args"` // the call's JSON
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
	mu  sync.Mutex
	out *json.Encoder
}

func (a *app) Event(topic, body string) {
	a.send(event{topic, body})
}

func (a *app) Radio(string) error {
	return errors.New("This device can't be a Bluetooth keyboard.")
}

func (a *app) Press(string) error {
	return errors.New("xenon can't press on this device.")
}

func (a *app) Frame(string, []byte) {}

func (a *app) run(x *bind.Xenon, r request) {
	switch r.Func {
	case "start":
		a.reply(r.ID, "", x.Start())
	case "call":
		body, err := x.Call(r.Name, r.Args)
		a.reply(r.ID, body, err)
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
