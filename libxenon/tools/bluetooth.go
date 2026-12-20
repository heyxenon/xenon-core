package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon-core/libxenon/control"
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// Bluetooth is what the bluetooth tools do on this device: through it, or
// through another device of the network, a device that can't press on
// itself, such as an iPhone, gets a Bluetooth keyboard, mouse and
// touchscreen.
type Bluetooth struct {
	// Press presses inputs on device, in order, through its keyboard.
	Press func(ctx context.Context, device string, inputs []control.Input) error
	// State is this device's own state, which says whose keyboard it is.
	State func() network.State
}

// swipeSteps is how many moves a swipe takes between its two ends.
const swipeSteps = 8

// settle is how long a press's animations take, as an app opening, before
// the screen shows what it did. A test shortens it.
var settle = time.Second

// pairing is a device paired with a Bluetooth keyboard of the network.
type pairing struct {
	Device       string `json:"device"`
	Keyboard     string `json:"keyboard"` // the device that is its keyboard
	Online       bool   `json:"online"`   // the keyboard is
	Linked       bool   `json:"linked"`   // connected to the device now
	ControlledBy string `json:"controlledBy,omitempty"`
}

type pairings struct {
	Pairings []pairing `json:"pairings"`
}

// The schemas are in catalogue/extended/bluetooth_*.jsonc.
type (
	bluetoothTapArgs struct {
		Device  string  `json:"device"`
		X       int     `json:"x"`
		Y       int     `json:"y"`
		Seconds float64 `json:"seconds,omitempty"`
	}
	bluetoothSwipeArgs struct {
		Device string `json:"device"`
		FromX  int    `json:"from_x"`
		FromY  int    `json:"from_y"`
		ToX    int    `json:"to_x"`
		ToY    int    `json:"to_y"`
	}
	bluetoothTypeArgs struct {
		Device string `json:"device"`
		Text   string `json:"text"`
	}
	bluetoothKeyArgs struct {
		Device string `json:"device"`
		Key    string `json:"key"`
	}
)

// bluetoothDone is the result of a press, in the shape every acting tool
// returns: what it did, then the device's screen as a picture, or why there
// is none.
type bluetoothDone struct {
	Device      string `json:"device"`
	Did         string `json:"did"`
	ScreenError string `json:"screen_error,omitempty"`
}

func (d Device) bluetoothStatus(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	list, err := d.pairings(ctx)
	if err != nil {
		return nil, nil, err
	}
	return nil, pairings{Pairings: list}, nil
}

func (d Device) bluetoothTap(ctx context.Context, _ *mcp.CallToolRequest, in bluetoothTapArgs) (*mcp.CallToolResult, any, error) {
	x, y := place(in.X), place(in.Y)
	down := control.Input{Touch: &control.Touch{X: x, Y: y, Down: true}}
	up := control.Input{Touch: &control.Touch{X: x, Y: y}}
	did := fmt.Sprintf("Tapped %d, %d", in.X, in.Y)
	if in.Seconds == 0 {
		return d.pressed(ctx, in.Device, did, down, up)
	}
	// A long press needs the finger to stay down, so the lift waits.
	if err := d.press(ctx, in.Device, down); err != nil {
		return nil, nil, err
	}
	if err := pause(ctx, time.Duration(in.Seconds*float64(time.Second))); err != nil {
		_ = d.press(context.WithoutCancel(ctx), in.Device, up) // the finger lifts even when the call ends
		return nil, nil, err
	}
	return d.pressed(ctx, in.Device, did+fmt.Sprintf(" for %g seconds", in.Seconds), up)
}

func (d Device) bluetoothSwipe(ctx context.Context, _ *mcp.CallToolRequest, in bluetoothSwipeArgs) (*mcp.CallToolResult, any, error) {
	did := fmt.Sprintf("Swiped from %d, %d to %d, %d", in.FromX, in.FromY, in.ToX, in.ToY)
	return d.pressed(ctx, in.Device, did, swipe(in)...)
}

func (d Device) bluetoothType(ctx context.Context, _ *mcp.CallToolRequest, in bluetoothTypeArgs) (*mcp.CallToolResult, any, error) {
	return d.pressed(ctx, in.Device, fmt.Sprintf("Typed “%s”", in.Text), control.Input{Text: in.Text})
}

func (d Device) bluetoothKey(ctx context.Context, _ *mcp.CallToolRequest, in bluetoothKeyArgs) (*mcp.CallToolResult, any, error) {
	inputs, err := control.KeyPress(in.Key)
	if err != nil {
		return nil, nil, err
	}
	return d.pressed(ctx, in.Device, "Pressed "+in.Key, inputs...)
}

// pressed presses inputs on device, then gives the model its screen once it
// has settled, so it sees what the press did. The press is done by then, so
// a look that fails is noted, never the tool's failure.
func (d Device) pressed(ctx context.Context, device, did string, inputs ...control.Input) (*mcp.CallToolResult, any, error) {
	if err := d.press(ctx, device, inputs...); err != nil {
		return nil, nil, err
	}
	done := bluetoothDone{Device: device, Did: did}
	if err := pause(ctx, settle); err != nil {
		done.ScreenError = err.Error()
		return pictured(done, nil)
	}
	picture, why := d.look(ctx, device)
	done.ScreenError = why
	return pictured(done, picture)
}

// press presses inputs on device through its Bluetooth keyboard, once this
// device is unlocked and the keyboard is online. A screen not shown here yet
// is shown first, which on an iPhone its keyboard brings up.
func (d Device) press(ctx context.Context, device string, inputs ...control.Input) error {
	if err := d.unlocked(ctx); err != nil {
		return err
	}
	if err := d.paired(ctx, device); err != nil {
		return err
	}
	if !d.Screens.Shows(device) {
		_ = d.showHere(ctx, shareScreenArgs{Device: device}) // one that won't show is the result's "screen"
	}
	return d.Bluetooth.Press(ctx, device, inputs)
}

// paired fails unless a keyboard of the network that is online is paired
// with device, and device's person hasn't stopped it there.
func (d Device) paired(ctx context.Context, device string) error {
	list, err := d.pairings(ctx)
	if err != nil {
		return err
	}
	told := d.stateOf(ctx, device)
	var offline string
	var stopped bool
	for _, p := range list {
		switch {
		case p.Device != device:
		case !p.Online:
			offline = p.Keyboard
		case slices.Contains(told.StoppedFor, p.Keyboard):
			stopped = true
		default:
			return nil
		}
	}
	switch {
	case stopped:
		return &words.Word{Key: "bluetooth.stopped_on", Args: words.Args{"device": device}}
	case offline != "":
		return &words.Word{Key: "bluetooth.keyboard_offline", Args: words.Args{"device": device, "keyboard": offline}}
	case told.NoBluetooth: // its doorbell is how a keyboard learns which bond is device's
		return &words.Word{Key: "bluetooth.iphone_no_bluetooth", Args: words.Args{"device": device}}
	}
	return &words.Word{Key: "bluetooth.no_keyboard", Args: words.Args{"device": device}}
}

// stateOf is what device tells of itself now, this device included; empty
// while it tells nothing.
func (d Device) stateOf(ctx context.Context, device string) network.State {
	if self, err := d.SelfName(); err == nil && self == device {
		return d.Bluetooth.State()
	}
	peers, _ := d.Peers(ctx)
	if i := slices.IndexFunc(peers, func(p network.Peer) bool { return p.Name == device }); i >= 0 {
		return peers[i].State
	}
	return network.State{}
}

// pairings lists the devices paired with a keyboard of the network, from
// what this device and its peers online say they are paired with.
func (d Device) pairings(ctx context.Context) ([]pairing, error) {
	self, err := d.SelfName()
	if err != nil {
		return nil, err
	}
	peers, err := d.Peers(ctx)
	if err != nil {
		return nil, err
	}
	keyboards := append([]network.Peer{{Name: self, Online: true, State: d.Bluetooth.State()}}, peers...)
	list := []pairing{}
	for _, k := range keyboards {
		for _, device := range k.State.BuddyFor {
			p := pairing{Device: device, Keyboard: k.Name, Online: k.Online, Linked: k.State.LinkedTo == device}
			if p.Linked {
				p.ControlledBy = k.State.ControlledBy
			}
			list = append(list, p)
		}
	}
	return list, nil
}

// pause waits for wait, or returns ctx's error once it ends first.
func pause(ctx context.Context, wait time.Duration) error {
	select {
	case <-time.After(wait):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// place turns a place from 0 to 1000 into control's 0 to 1.
func place(at int) float64 {
	return float64(at) / 1000
}

// swipe is a finger going down at one end, moving in even steps, and lifting
// at the other.
func swipe(in bluetoothSwipeArgs) []control.Input {
	inputs := []control.Input{{Touch: &control.Touch{X: place(in.FromX), Y: place(in.FromY), Down: true}}}
	for i := 1; i <= swipeSteps; i++ {
		x := in.FromX + (in.ToX-in.FromX)*i/swipeSteps
		y := in.FromY + (in.ToY-in.FromY)*i/swipeSteps
		inputs = append(inputs, control.Input{Touch: &control.Touch{X: place(x), Y: place(y), Down: true}})
	}
	return append(inputs, control.Input{Touch: &control.Touch{X: place(in.ToX), Y: place(in.ToY)}})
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
