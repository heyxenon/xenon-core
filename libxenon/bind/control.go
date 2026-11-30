package bind

import (
	"context"
	"time"

	"github.com/heyxenon/xenon/libxenon/control"
)

// controlCall is the control call named name, or nil if there's none.
func controlCall(ctx context.Context, name string, buddy *control.Buddy, controller *control.Controller) func(args string) (string, error) {
	switch name {
	case "pair": // e.g. {"device":"iphone","bluetooth":"iPhone"}; returns once accepted on both. With "buddy":"s26", that device pairs instead
		return with(func(a struct{ Device, Bluetooth, Buddy string }) error {
			return buddy.Pair(ctx, a.Device, a.Bluetooth, a.Buddy)
		})
	case "forget": // e.g. {"device":"iphone"}; with "buddy":"s26", that device forgets it instead
		return with(func(a struct{ Device, Buddy string }) error { return buddy.Forget(ctx, a.Device, a.Buddy) })
	case "control": // e.g. {"target":"iphone"}; the event "released" says when it ends
		return with(func(a struct{ Target string }) error { return controller.Control(ctx, a.Target) })
	case "press": // e.g. {"target":"iphone","text":"hi"}
		return with(func(a struct {
			Target string
			control.Input
		}) error {
			return controller.Press(ctx, a.Target, a.Input)
		})
	case "release": // e.g. {"target":"iphone"}
		return with(func(a struct{ Target string }) error { controller.Release(a.Target); return nil })
	case "stopControl": // {}; ends the control of this device by the one pressing on it now
		return with(func(struct{}) error { buddy.StopControl(); return nil })
	}
	return nil
}

// toolIdle is how long the tools keep control of a device after their last
// press, so presses in a row don't connect Bluetooth again each time.
const toolIdle = 2 * time.Minute

// forgetKeyboard unpairs device's Bluetooth keyboard for the tool
// bluetooth_forget.
func (x *Xenon) forgetKeyboard(ctx context.Context, device, via string) error {
	buddy, _, err := x.controlNow()
	if err != nil {
		return err
	}
	return buddy.Forget(ctx, device, via)
}

// pressForTool presses inputs on device for the bluetooth tools, taking
// control of it first when this device doesn't have it.
func (x *Xenon) pressForTool(ctx context.Context, device string, inputs []control.Input) error {
	_, controller, err := x.controlNow()
	if err != nil {
		return err
	}
	tookIt := false
	if !controller.Controls(device) {
		if err := controller.Control(ctx, device); err != nil {
			return err
		}
		tookIt = true
	}
	x.keepToolControl(device, tookIt)
	for _, in := range inputs {
		if err := controller.Press(ctx, device, in); err != nil {
			return err
		}
	}
	return nil
}

// keepToolControl lets go of device toolIdle after the tools last pressed on
// it, when the tools took control of it rather than the person.
func (x *Xenon) keepToolControl(device string, tookIt bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if idle := x.toolControls[device]; idle != nil {
		idle.Reset(toolIdle)
		return
	}
	if !tookIt {
		return
	}
	x.toolControls[device] = time.AfterFunc(toolIdle, func() {
		x.mu.Lock()
		delete(x.toolControls, device)
		controller := x.controller
		x.mu.Unlock()
		controller.Release(device)
	})
}

// pressOnce presses inputs on device and lets go after, unless this device
// controlled it already: whoever presses next takes control, as the model
// on an iPhone it just woke does, through the same keyboard.
func (x *Xenon) pressOnce(ctx context.Context, device string, inputs []control.Input) error {
	_, controller, err := x.controlNow()
	if err != nil {
		return err
	}
	if !controller.Controls(device) {
		if err := controller.Control(ctx, device); err != nil {
			return err
		}
		defer controller.Release(device)
	}
	for _, in := range inputs {
		if err := controller.Press(ctx, device, in); err != nil {
			return err
		}
	}
	return nil
}

// controlNow is this device's buddy and controller, once it has joined the
// network.
func (x *Xenon) controlNow() (*control.Buddy, *control.Controller, error) {
	if _, err := x.node(); err != nil {
		return nil, nil, err
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.buddy, x.controller, nil
}
