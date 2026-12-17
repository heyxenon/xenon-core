package control

import (
	"context"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

var errBusy = &words.Word{Key: "control.other_pressing"}

// StopControl ends the control of the device pressing here now, as the
// person on this device asks.
func (b *Buddy) StopControl() {
	b.stopMu.Lock()
	stop := b.stopServing
	b.stopMu.Unlock()
	if stop != nil {
		stop()
	}
}

// serving keeps how to end the control served now, or nil once it ended.
func (b *Buddy) serving(stop context.CancelFunc) {
	b.stopMu.Lock()
	defer b.stopMu.Unlock()
	b.stopServing = stop
}

// open makes controller the one pressing here and readies pressing on target:
// this device itself, or one it is the Bluetooth keyboard of. An empty Input
// links that keyboard, or checks the presser is on. On failure nothing stays
// claimed.
func (b *Buddy) open(controller, target string) (func(Input) error, error) {
	if !b.take(controller) {
		return nil, errBusy
	}
	press := b.self
	if target != b.node.Name {
		press = func(in Input) error { return b.Press(target, in) }
	}
	if err := press(Input{}); err != nil {
		b.letGo(target)
		return nil, err
	}
	return press, nil
}

// take makes controller the one pressing here, if nobody is.
func (b *Buddy) take(controller string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.node.StateOf(b.node.Name).ControlledBy != "" {
		return false
	}
	b.node.SetState(func(s *network.State) { s.ControlledBy = controller })
	return true
}

// letGo lets go of everything on target and frees this device for the next
// controller.
func (b *Buddy) letGo(target string) {
	if target == b.node.Name {
		_ = b.self(Input{Release: true})
	} else {
		_ = b.Press(target, Input{Release: true})
	}
	b.node.SetState(func(s *network.State) { s.ControlledBy = "" })
}
