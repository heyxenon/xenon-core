package bind

import (
	"context"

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
	case "control": // e.g. {"target":"iphone"}; a target that presses on itself asks its person first, and the event "released" says when it ends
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
	case "allowControl": // e.g. {"device":"mac","allow":true,"always":true}, the person's answer to the event "controlAsked"
		return with(func(a struct {
			Device        string
			Allow, Always bool
		}) error {
			return buddy.Allow(a.Device, a.Allow, a.Always)
		})
	case "stopControl": // {}; ends the control of this device by the one pressing on it now
		return with(func(struct{}) error { buddy.StopControl(); return nil })
	}
	return nil
}
