package bind

import (
	"sync"
	"time"
)

// toolIdle is how long the tools keep control of a device after their last
// press, so presses in a row don't connect Bluetooth again each time.
const toolIdle = 2 * time.Minute

// holds are the devices the tools took control of: each is let go of idle
// after the tools last pressed on it, or once the turn that took it ends,
// whichever comes first.
type holds struct {
	idle    time.Duration
	release func(device string)

	mu     sync.Mutex
	timers map[string]*time.Timer // by device
}

func newHolds(idle time.Duration, release func(device string)) *holds {
	return &holds{idle: idle, release: release, timers: map[string]*time.Timer{}}
}

// keep starts device's idle wait over, when the tools took control of it now
// or hold it already; control the person took isn't theirs to let go of.
func (h *holds) keep(device string, tookIt bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	timer := h.timers[device]
	if timer != nil && timer.Stop() {
		timer.Reset(h.idle)
		return
	}
	if timer == nil && !tookIt {
		return
	}
	// A timer that fired already lets go unless it finds itself replaced here.
	timer = time.AfterFunc(h.idle, func() {
		h.mu.Lock()
		mine := h.timers[device] == timer // not let go of since, nor taken again
		if mine {
			delete(h.timers, device)
		}
		h.mu.Unlock()
		if mine {
			h.release(device)
		}
	})
	h.timers[device] = timer
}

// drop gives device over to the person, who presses on it now: the tools
// no longer let go of it.
func (h *holds) drop(device string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if timer := h.timers[device]; timer != nil {
		timer.Stop()
		delete(h.timers, device)
	}
}

// releaseAll lets go of every device held, as the turn ends.
func (h *holds) releaseAll() {
	h.mu.Lock()
	held := h.timers
	h.timers = map[string]*time.Timer{}
	h.mu.Unlock()
	for device, timer := range held {
		timer.Stop()
		h.release(device)
	}
}
