// Command xenon-c builds package bind as a C library, for the Windows app,
// which can't use gomobile. The Linux app runs cmd/xenon-stdio instead.
//
//	./build.sh desktop
//
// Every function returns an error string, or NULL when it worked. Strings
// Go hands out, errors included, are freed with xenon_free.
package main

/*
#include <stdint.h>
#include <stdlib.h>

typedef void (*xenon_event)(uintptr_t app, char *topic, char *body);

static void call_event(xenon_event f, uintptr_t app, char *topic, char *body) {
	f(app, topic, body);
}
*/
import "C"

import (
	"errors"
	"runtime/cgo"
	"unsafe"

	"github.com/heyxenon/xenon/libxenon/bind"
)

func main() {}

// host calls the app's event function with the app's own pointer.
type host struct {
	event C.xenon_event
	app   C.uintptr_t
}

func (h host) Event(topic, body string) {
	t, b := C.CString(topic), C.CString(body)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(b))
	C.call_event(h.event, h.app, t, b)
}

func (h host) Radio(string) error {
	return errors.New("This device can't be a Bluetooth keyboard.")
}

func (h host) Press(string) error {
	return errors.New("xenon can't press on this device.")
}

func (h host) Frame(string, []byte) {}

//export xenon_new
func xenon_new(settings *C.char, event C.xenon_event, app C.uintptr_t, xenon *C.uintptr_t) *C.char {
	x, err := bind.New(C.GoString(settings), host{event, app})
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

//export xenon_free
func xenon_free(s *C.char) {
	C.free(unsafe.Pointer(s))
}

func xenonOf(xenon C.uintptr_t) *bind.Xenon {
	return cgo.Handle(xenon).Value().(*bind.Xenon)
}
