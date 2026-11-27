// Command xenon-c builds package bind as a C library, for the Windows app,
// which can't use gomobile. The Linux app runs cmd/xenon-stdio instead.
//
//	./build.sh desktop
//
// Every function returns an error string, or NULL when it worked. Strings
// Go hands out, errors included, are freed with xenon_free.
//
// Go calls the app back on its own threads: press with each input to press
// on this device, a control.Input as JSON, in the order given, and frame with
// each frame of a screen this device watches, H.264 in Annex B that is only
// valid during the call. A desktop is never another device's Bluetooth
// keyboard, so Radio refuses.
package main

/*
#include <stdint.h>
#include <stdlib.h>

typedef void (*xenon_event)(uintptr_t app, char *topic, char *body);
typedef void (*xenon_press)(uintptr_t app, char *input);
typedef void (*xenon_frame)(uintptr_t app, char *device, void *data, int length);

static void call_event(xenon_event f, uintptr_t app, char *topic, char *body) {
	f(app, topic, body);
}

static void call_press(xenon_press f, uintptr_t app, char *input) {
	f(app, input);
}

static void call_frame(xenon_frame f, uintptr_t app, char *device, void *data, int length) {
	f(app, device, data, length);
}
*/
import "C"

import (
	"errors"
	"runtime/cgo"
	"sync/atomic"
	"unsafe"

	"github.com/heyxenon/xenon/libxenon/bind"
	"github.com/heyxenon/xenon/libxenon/internal/desktop"
)

func main() {}

// host calls the app's functions with the app's own pointer, and reaches
// the browser and the secret store itself.
type host struct {
	desktop.Host
	event   C.xenon_event
	press   C.xenon_press
	frame   C.xenon_frame
	app     C.uintptr_t
	presses atomic.Bool // the app said it can press on this device
}

func (h *host) Event(topic, body string) {
	t, b := C.CString(topic), C.CString(body)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(b))
	C.call_event(h.event, h.app, t, b)
}

func (h *host) Radio(string) error {
	return errors.New("This device can't be a Bluetooth keyboard.")
}

// Press hands input to the app, once it said it can press here.
func (h *host) Press(input string) error {
	if !h.presses.Load() {
		return errors.New("xenon can't press on this device.")
	}
	in := C.CString(input)
	defer C.free(unsafe.Pointer(in))
	C.call_press(h.press, h.app, in)
	return nil
}

func (h *host) Frame(device string, frame []byte) {
	if len(frame) == 0 {
		return
	}
	d := C.CString(device)
	defer C.free(unsafe.Pointer(d))
	C.call_frame(h.frame, h.app, d, unsafe.Pointer(&frame[0]), C.int(len(frame)))
}

// session is what a handle from xenon_new holds.
type session struct {
	xenon *bind.Xenon
	host  *host
}

//export xenon_new
func xenon_new(settings *C.char, event C.xenon_event, press C.xenon_press, frame C.xenon_frame, app C.uintptr_t, xenon *C.uintptr_t) *C.char {
	h := &host{event: event, press: press, frame: frame, app: app}
	x, err := bind.New(C.GoString(settings), h)
	if err != nil {
		return C.CString(err.Error())
	}
	*xenon = C.uintptr_t(cgo.NewHandle(&session{x, h}))
	return nil
}

//export xenon_start
func xenon_start(xenon C.uintptr_t) *C.char {
	if err := sessionOf(xenon).xenon.Start(); err != nil {
		return C.CString(err.Error())
	}
	return nil
}

// xenon_stop takes the device off the network; the handle is no longer valid afterwards.
//
//export xenon_stop
func xenon_stop(xenon C.uintptr_t) {
	sessionOf(xenon).xenon.Stop()
	cgo.Handle(xenon).Delete()
}

//export xenon_call
func xenon_call(xenon C.uintptr_t, name, args *C.char, out **C.char) *C.char {
	body, err := sessionOf(xenon).xenon.Call(C.GoString(name), C.GoString(args))
	if err != nil {
		return C.CString(err.Error())
	}
	*out = C.CString(body)
	return nil
}

// xenon_set_presses says whether this device can press on itself now.
//
//export xenon_set_presses
func xenon_set_presses(xenon C.uintptr_t, on C.int) {
	s := sessionOf(xenon)
	s.host.presses.Store(on != 0)
	s.xenon.SetPresses(on != 0)
}

// xenon_share_frame sends one frame of this device's screen, H.264 in Annex
// B captured at micros, to every watcher.
//
//export xenon_share_frame
func xenon_share_frame(xenon C.uintptr_t, data unsafe.Pointer, length C.int, micros C.int64_t) {
	// A copy, since the app may reuse its buffer once this returns.
	sessionOf(xenon).xenon.ShareFrame(C.GoBytes(data, length), int64(micros))
}

//export xenon_free
func xenon_free(s *C.char) {
	C.free(unsafe.Pointer(s))
}

func sessionOf(xenon C.uintptr_t) *session {
	return cgo.Handle(xenon).Value().(*session)
}
