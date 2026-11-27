package tools

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Screens is what share_screen does on this device.
type Screens struct {
	// StopShowing ends every watch of this screen; sharing stays on.
	StopShowing func()
	// Watch shows device's screen here, and with control takes control of
	// it.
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
// does the work, so its own app opens the screen.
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
	case in.Device == self && in.Stop:
		d.Screens.StopShowing()
	case in.Device == self:
		err = errors.New("on is the device to show this screen on; it shows here already.")
	default:
		err = d.showHere(ctx, in)
	}
	if err != nil {
		return nil, nil, err
	}
	return nil, shown, nil
}

// showHere shows another device's screen on this one, or with stop stops
// showing it.
func (d Device) showHere(ctx context.Context, in shareScreenArgs) error {
	if in.Stop {
		d.Screens.Unwatch(in.Device)
		return nil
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
