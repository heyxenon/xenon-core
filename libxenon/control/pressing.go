package control

import (
	"context"
	"errors"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

var errBusy = &words.Word{Key: "control.other_pressing"}

var errOwnDevice = &words.Word{Key: "control.own_device"}

// StopControl ends all control of this device, as the person on it asks:
// the device pressing here now, and every keyboard pressing on this device,
// which stays stopped until AllowControl.
func (b *Buddy) StopControl(ctx context.Context) error {
	b.stopServed()
	peers, err := b.node.Peers(ctx)
	if err != nil {
		return err
	}
	var keyboards []string
	for _, p := range peers {
		if p.Online && busyOn(p.State, b.node.Name) != "" {
			keyboards = append(keyboards, p.Name)
		}
	}
	var errs []error
	for _, keyboard := range keyboards {
		errs = append(errs, b.db.Save(&stop{Device: keyboard}).Error)
	}
	// Told before the keyboards let go, so their next press already refuses.
	errs = append(errs, b.publish())
	for _, keyboard := range keyboards {
		errs = append(errs, b.node.Call(ctx, keyboard, "POST", stopPath, nil, nil))
	}
	return errors.Join(errs...)
}

// AllowControl lets keyboard press on this device again after a Stop.
func (b *Buddy) AllowControl(keyboard string) error {
	if err := b.db.Delete(&stop{Device: keyboard}).Error; err != nil {
		return err
	}
	return b.publish()
}

// stopServed ends the control this device serves now, if any.
func (b *Buddy) stopServed() {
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
	if network.Store && target == b.node.Name {
		return nil, errOwnDevice
	}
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
