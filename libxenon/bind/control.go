package bind

import (
	"context"

	"google.golang.org/genai"

	"github.com/heyxenon/xenon-core/libxenon/chats"
	"github.com/heyxenon/xenon-core/libxenon/control"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

// controlCall is the control call named name, or nil if there's none. The
// person pressing on a device the tools hold takes it over from them.
func controlCall(ctx context.Context, name string, buddy *control.Buddy, controller *control.Controller, tools *holds) func(args string) (string, error) {
	switch name {
	case "control": // e.g. {"target":"iphone"}; the event "released" says when it ends
		return with(func(a struct{ Target string }) error {
			tools.drop(a.Target)
			return controller.Control(ctx, a.Target)
		})
	case "press": // e.g. {"target":"iphone","text":"hi"}
		return with(func(a struct {
			Target string
			control.Input
		}) error {
			tools.drop(a.Target)
			return controller.Press(ctx, a.Target, a.Input)
		})
	case "release": // e.g. {"target":"iphone"}
		return with(func(a struct{ Target string }) error {
			tools.drop(a.Target)
			controller.Release(a.Target)
			return nil
		})
	case "stopControl": // {}; ends all control of this device: the one pressing here, and every keyboard pressing on it, until allowControl
		return with(func(struct{}) error { return buddy.StopControl(ctx) })
	case "allowControl": // e.g. {"device":"mac"}; lets a keyboard stopped here press on this device again
		return with(func(a struct{ Device string }) error { return buddy.AllowControl(a.Device) })
	}
	return nil
}

// pressForTool presses inputs on device for the bluetooth tools. Control it
// takes lasts until the turn ends, or toolIdle after the last press.
func (x *Xenon) pressForTool(ctx context.Context, device string, inputs []control.Input) error {
	tookIt, err := x.pressOn(ctx, device, inputs)
	x.toolHolds.keep(device, tookIt)
	return err
}

// pressOn presses inputs on device, taking control of it first when this
// device doesn't have it, and says whether it took it.
func (x *Xenon) pressOn(ctx context.Context, device string, inputs []control.Input) (tookIt bool, err error) {
	_, controller, err := x.controlNow()
	if err != nil {
		return false, err
	}
	if !controller.Controls(device) {
		if err := controller.Control(ctx, device); err != nil {
			return false, err
		}
		tookIt = true
	}
	for _, in := range inputs {
		if err := controller.Press(ctx, device, in); err != nil {
			return tookIt, err
		}
	}
	return tookIt, nil
}

// releaseFromTools lets go of device for the tools.
func (x *Xenon) releaseFromTools(device string) {
	if _, controller, err := x.controlNow(); err == nil {
		controller.Release(device)
	}
}

// toolTurn is an agent whose turns, as each ends, let go of every device
// its tools took control of; a device runs one turn at a time.
type toolTurn struct {
	chats.Agent
	holds *holds
}

func (t toolTurn) Answer(ctx context.Context, chat string, messages []thinking.Message, onParts func([]*genai.Part)) error {
	defer t.holds.releaseAll()
	return t.Agent.Answer(ctx, chat, messages, onParts)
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
