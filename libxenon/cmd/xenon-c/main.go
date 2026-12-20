// Command xenon-c builds package bind as a C library, for the Windows app,
// which can't use gomobile. The Linux app runs cmd/xenon-stdio instead.
//
//	./build.sh desktop
//
// xenon_new, xenon_start and xenon_call return an error string, or NULL when
// they worked. Strings Go hands out, errors included, are freed with xenon_free.
//
// Go calls the app back on its own threads: press with each input to press
// on this device, a control.Input as JSON, in the order given, and frame with
// each frame of a screen this device watches, H.264 in Annex B that is only
// valid during the call; and radio with each Bluetooth op, a control.Op as
// JSON, ending it with xenon_radio_done.
package main

/*
#include <stdint.h>
#include <stdlib.h>

typedef void (*xenon_event)(uintptr_t app, char *topic, char *body);
typedef void (*xenon_press)(uintptr_t app, char *input);
typedef void (*xenon_frame)(uintptr_t app, char *device, void *data, int length);
typedef void (*xenon_radio)(uintptr_t app, char *op, uintptr_t done);

static void call_event(xenon_event f, uintptr_t app, char *topic, char *body) {
	f(app, topic, body);
}

static void call_press(xenon_press f, uintptr_t app, char *input) {
	f(app, input);
}

static void call_frame(xenon_frame f, uintptr_t app, char *device, void *data, int length) {
	f(app, device, data, length);
}

static void call_radio(xenon_radio f, uintptr_t app, char *op, uintptr_t done) {
	f(app, op, done);
}
*/
import "C"

import (
	"errors"
	"runtime/cgo"
	"unsafe"

	"github.com/heyxenon/xenon-core/libxenon/bind"
	"github.com/heyxenon/xenon-core/libxenon/internal/desktop"
)

func main() {}

// host calls the app's functions with the app's own pointer, and reaches
// the browser and the secret store itself.
type host struct {
	desktop.Host
	event C.xenon_event
	press C.xenon_press
	frame C.xenon_frame
	radio C.xenon_radio
	app   C.uintptr_t
}

func (h host) Event(topic, body string) {
	h.Told(topic, body) // the speaker is Go's here
	t, b := C.CString(topic), C.CString(body)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(b))
	C.call_event(h.event, h.app, t, b)
}

// Radio has the app's Bluetooth do op and waits until the app says it's done.
func (h host) Radio(op string) error {
	done := make(chan error, 1)
	handle := cgo.NewHandle(done)
	defer handle.Delete()
	o := C.CString(op)
	defer C.free(unsafe.Pointer(o))
	C.call_radio(h.radio, h.app, o, C.uintptr_t(handle))
	return <-done
}

func (h host) Press(input string) error {
	in := C.CString(input)
	defer C.free(unsafe.Pointer(in))
	C.call_press(h.press, h.app, in)
	return nil
}

func (h host) Frame(device string, frame []byte) {
	if len(frame) == 0 {
		return
	}
	d := C.CString(device)
	defer C.free(unsafe.Pointer(d))
	C.call_frame(h.frame, h.app, d, unsafe.Pointer(&frame[0]), C.int(len(frame)))
}

//export xenon_new
func xenon_new(settings *C.char, event C.xenon_event, press C.xenon_press, frame C.xenon_frame, radio C.xenon_radio, app C.uintptr_t, xenon *C.uintptr_t) *C.char {
	x, err := bind.New(C.GoString(settings), host{event: event, press: press, frame: frame, radio: radio, app: app})
	if err != nil {
		return C.CString(err.Error())
	}
	*xenon = C.uintptr_t(cgo.NewHandle(x))
	return nil
}

//export xenon_start
func xenon_start(xenon C.uintptr_t) *C.char {
	if err := xenonOf(xenon).Start(); err != nil {
		return C.CString(err.Error())
	}
	return nil
}

// xenon_stop takes the device off the network; the handle is no longer valid afterwards.
//
//export xenon_stop
func xenon_stop(xenon C.uintptr_t) {
	xenonOf(xenon).Stop()
	cgo.Handle(xenon).Delete()
}

//export xenon_call
func xenon_call(xenon C.uintptr_t, name, args *C.char, out **C.char) *C.char {
	body, err := xenonOf(xenon).Call(C.GoString(name), C.GoString(args))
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
	xenonOf(xenon).SetPresses(on != 0)
}

// xenon_share_frame sends one frame of this device's screen, H.264 in Annex
// B captured at micros, to every watcher.
//
//export xenon_share_frame
func xenon_share_frame(xenon C.uintptr_t, data unsafe.Pointer, length C.int, micros C.int64_t) {
	// A copy, since the app may reuse its buffer once this returns.
	xenonOf(xenon).ShareFrame(C.GoBytes(data, length), int64(micros))
}

// xenon_radio_done ends the radio op done, which failed when why isn't NULL.
//
//export xenon_radio_done
func xenon_radio_done(done C.uintptr_t, why *C.char) {
	var err error
	if why != nil {
		err = errors.New(C.GoString(why))
	}
	cgo.Handle(done).Value().(chan error) <- err
}

//export xenon_free
func xenon_free(s *C.char) {
	C.free(unsafe.Pointer(s))
}

func xenonOf(xenon C.uintptr_t) *bind.Xenon {
	return cgo.Handle(xenon).Value().(*bind.Xenon)
}
