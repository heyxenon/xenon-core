package tools

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon/libxenon/internal/wait"
)

// Screens is what share_screen does on this device.
type Screens struct {
	// StopShowing ends every watch of this screen.
	StopShowing func()
	// Watch shows device's screen here, returning once it shows, and with
	// control takes control of it.
	Watch func(ctx context.Context, device string, control bool) error
	// Unwatch stops showing device's screen here, and lets go of it.
	Unwatch func(device string)
	// Shows says whether device's screen shows here now.
	Shows func(device string) bool
	// Picture is device's screen as it shows here now, a JPEG, or fails
	// with why there is none, such as "not shown".
	Picture func(ctx context.Context, device string) ([]byte, error)
}

// The schema is in catalogue/standard/share_screen.jsonc.
type shareScreenArgs struct {
	Device  string `json:"device,omitempty"`
	On      string `json:"on,omitempty"`
	Control bool   `json:"control,omitempty"`
	Stop    bool   `json:"stop,omitempty"`
}

// screenShown is share_screen's result. A screen shown here also comes as a
// picture, or Screen says why it doesn't.
type screenShown struct {
	Device  string `json:"device"` // the screen
	On      string `json:"on"`     // where it shows; the same device when only its watches ended
	Stopped bool   `json:"stopped,omitempty"`
	Screen  string `json:"screen,omitempty"`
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
	var picture []byte
	switch {
	case in.On != self:
		err = d.runTool(ctx, in.On, "share_screen", map[string]any{"device": in.Device, "on": in.On, "control": in.Control, "stop": in.Stop})
	case in.Device == self && in.Control:
		err = errors.New("control takes another device's screen, not this one's.")
	case in.Device == self && in.Stop:
		d.Screens.StopShowing()
	case in.Device == self:
		err = errors.New("on is the device to show this screen on; it shows here already.")
	case in.Stop:
		d.Screens.Unwatch(in.Device)
	default:
		if err = d.showHere(ctx, in); err == nil {
			picture, shown.Screen = d.look(ctx, in.Device)
		}
	}
	if err != nil {
		return nil, nil, err
	}
	return pictured(shown, picture)
}

// showHere shows another device's screen on this one. A screen not shown
// within wait.Limit stays open, as its person may still be answering a
// prompt to share it.
func (d Device) showHere(ctx context.Context, in shareScreenArgs) error {
	ctx, cancel := context.WithTimeout(ctx, wait.Limit)
	defer cancel()
	err := d.Screens.Watch(ctx, in.Device, in.Control)
	if errors.Is(err, context.DeadlineExceeded) {
		return wait.ErrWaiting
	}
	return err
}

// look is device's screen as this device shows it, for the model to see; or,
// when there is none, why, in a word or two.
func (d Device) look(ctx context.Context, device string) ([]byte, string) {
	picture, err := d.Screens.Picture(ctx, device)
	if err != nil {
		return nil, err.Error()
	}
	return picture, ""
}

// runTool runs one of another device's tools, failing with its error.
func (d Device) runTool(ctx context.Context, device, tool string, arguments map[string]any) error {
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
		return errors.New(firstText(result))
	}
	return nil
}
