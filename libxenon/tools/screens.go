package tools

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Screens is what share_screen does on this device.
type Screens struct {
	// Share turns sharing of this screen on, once the person here allows it.
	Share func(ctx context.Context) error
	// StopShowing ends every watch of this screen; sharing stays on.
	StopShowing func()
	// Watch shows device's screen here, and with control takes control of
	// it, once the person there allows it.
	Watch func(ctx context.Context, device string, control bool) error
	// Unwatch stops showing device's screen here, and lets go of it.
	Unwatch func(device string)
}

// The schema is in catalogue/standard/share_screen.jsonc.
type shareScreenArgs struct {
	Device  string `json:"device,omitempty"`
	On      string `json:"on,omitempty"`
	Control bool   `json:"control,omitempty"`
	Stop    bool   `json:"stop,omitempty"`
}

// screenShown is share_screen's result.
type screenShown struct {
	Device  string `json:"device"` // the screen
	On      string `json:"on"`     // where it shows; the same device when only its sharing changed
	Stopped bool   `json:"stopped,omitempty"`
}

// shareScreen shows one device's screen on another. The device that shows it
// does the work, so its own app opens the screen, and it first has the
// shared device turn sharing on, which that device's person allows.
func (d Device) shareScreen(ctx context.Context, _ *mcp.CallToolRequest, in shareScreenArgs) (*mcp.CallToolResult, any, error) {
	self, err := d.SelfName()
	if err != nil {
		return nil, nil, err
	}
	if in.Device == "" {
		in.Device = self
	}
	if in.On == "" {
		in.On = self
	}
	shown := screenShown{Device: in.Device, On: in.On, Stopped: in.Stop}
	switch {
	case in.On != self:
		err = d.runTool(ctx, in.On, "share_screen", in)
	case in.Device == self && in.Control:
		err = errors.New("control takes another device's screen, not this one's.")
	case in.Device == self:
		err = d.shareHere(ctx, in.Stop)
	default:
		err = d.showHere(ctx, in)
	}
	if err != nil {
		return nil, nil, err
	}
	return nil, shown, nil
}

// shareHere turns sharing of this screen on, or with stop ends every watch
// of it.
func (d Device) shareHere(ctx context.Context, stop bool) error {
	if stop {
		d.Screens.StopShowing()
		return nil
	}
	if err := d.unlocked(ctx); err != nil {
		return err
	}
	return d.Screens.Share(ctx)
}

// showHere shows another device's screen on this one, after that device
// turned its sharing on, or with stop stops showing it.
func (d Device) showHere(ctx context.Context, in shareScreenArgs) error {
	if in.Stop {
		d.Screens.Unwatch(in.Device)
		return nil
	}
	if err := d.runTool(ctx, in.Device, "share_screen", shareScreenArgs{}); err != nil {
		return err
	}
	return d.Screens.Watch(ctx, in.Device, in.Control)
}

// runTool runs one of another device's tools, failing with its error.
func (d Device) runTool(ctx context.Context, device, tool string, args any) error {
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	var arguments map[string]any
	if err := json.Unmarshal(raw, &arguments); err != nil {
		return err
	}
	session, err := d.open(ctx, device)
	if err != nil {
		return err
	}
	defer session.Close()
	result, err := callTool(ctx, session, useDeviceArgs{Device: device, Tool: tool, Arguments: arguments})
	if err != nil {
		return err
	}
	if result.IsError {
		return errors.New(textOf(result))
	}
	return nil
}

// textOf is the text a tool's result holds.
func textOf(result *mcp.CallToolResult) string {
	for _, c := range result.Content {
		if text, ok := c.(*mcp.TextContent); ok {
			return text.Text
		}
	}
	return ""
}

var errLocked = errors.New("The screen is locked. Ask the person to unlock it.")

// unlocked fails while this device is locked, for the tools that act for a
// person who may not be there, as far as its app's device_state tells.
func (d Device) unlocked(ctx context.Context) error {
	if !slices.Contains(d.AppTools, "device_state") {
		return nil
	}
	state, err := d.RunOnApp(ctx, "device_state", map[string]any{})
	if err != nil {
		return err
	}
	if locked, _ := state["locked"].(bool); locked {
		return errLocked
	}
	return nil
}
