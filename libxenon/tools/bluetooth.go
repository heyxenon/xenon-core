package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon/libxenon/control"
	"github.com/heyxenon/xenon/libxenon/network"
)

// Bluetooth is what the bluetooth tools do on this device: through it, or
// through another device of the network, a device that can't run xenon,
// such as a TV, gets a Bluetooth keyboard, mouse and touchscreen.
type Bluetooth struct {
	// Pair pairs this device, or via, as device's keyboard, under the name
	// device has in its own Bluetooth settings.
	Pair func(ctx context.Context, device, name, via string) error
	// Forget unpairs device's keyboard on this device, or on via.
	Forget func(ctx context.Context, device, via string) error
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
	bluetoothPairArgs struct {
		Device        string `json:"device"`
		BluetoothName string `json:"bluetooth_name"`
		Via           string `json:"via,omitempty"`
	}
	bluetoothForgetArgs struct {
		Device string `json:"device"`
		Via    string `json:"via,omitempty"`
	}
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

// bluetoothDone is the result of a tool that did what it was asked. A press
// also has the device's screen as a picture, or Screen says why it has none.
type bluetoothDone struct {
	Device string `json:"device"`
	Screen string `json:"screen,omitempty"`
}

func (d Device) bluetoothPair(ctx context.Context, _ *mcp.CallToolRequest, in bluetoothPairArgs) (*mcp.CallToolResult, any, error) {
	if err := d.unlocked(ctx); err != nil {
		return nil, nil, err
	}
	if err := d.Bluetooth.Pair(ctx, in.Device, in.BluetoothName, in.Via); err != nil {
		return nil, nil, err
	}
	return nil, bluetoothDone{Device: in.Device}, nil
}

func (d Device) bluetoothForget(ctx context.Context, _ *mcp.CallToolRequest, in bluetoothForgetArgs) (*mcp.CallToolResult, any, error) {
	if err := d.unlocked(ctx); err != nil {
		return nil, nil, err
	}
	if err := d.Bluetooth.Forget(ctx, in.Device, in.Via); err != nil {
		return nil, nil, err
	}
	return nil, bluetoothDone{Device: in.Device}, nil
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
	if in.Seconds == 0 {
		return d.pressed(ctx, in.Device, down, up)
	}
	// A long press needs the finger to stay down, so the lift waits.
	if err := d.press(ctx, in.Device, down); err != nil {
		return nil, nil, err
	}
	time.Sleep(time.Duration(in.Seconds * float64(time.Second)))
	return d.pressed(ctx, in.Device, up)
}

func (d Device) bluetoothSwipe(ctx context.Context, _ *mcp.CallToolRequest, in bluetoothSwipeArgs) (*mcp.CallToolResult, any, error) {
	return d.pressed(ctx, in.Device, swipe(in)...)
}

func (d Device) bluetoothType(ctx context.Context, _ *mcp.CallToolRequest, in bluetoothTypeArgs) (*mcp.CallToolResult, any, error) {
	return d.pressed(ctx, in.Device, control.Input{Text: in.Text})
}

func (d Device) bluetoothKey(ctx context.Context, _ *mcp.CallToolRequest, in bluetoothKeyArgs) (*mcp.CallToolResult, any, error) {
	inputs, err := keyPress(in.Key)
	if err != nil {
		return nil, nil, err
	}
	return d.pressed(ctx, in.Device, inputs...)
}

// pressed presses inputs on device, then gives the model its screen once it
// has settled, so it sees what the press did.
func (d Device) pressed(ctx context.Context, device string, inputs ...control.Input) (*mcp.CallToolResult, any, error) {
	if err := d.press(ctx, device, inputs...); err != nil {
		return nil, nil, err
	}
	time.Sleep(settle)
	picture, why := d.look(ctx, device)
	return pictured(bluetoothDone{Device: device, Screen: why}, picture)
}

// press presses inputs on device through its Bluetooth keyboard, once this
// device is unlocked and the keyboard is online.
func (d Device) press(ctx context.Context, device string, inputs ...control.Input) error {
	if err := d.unlocked(ctx); err != nil {
		return err
	}
	if err := d.paired(ctx, device); err != nil {
		return err
	}
	return d.Bluetooth.Press(ctx, device, inputs)
}

// paired fails unless a keyboard of the network that is online is paired
// with device.
func (d Device) paired(ctx context.Context, device string) error {
	list, err := d.pairings(ctx)
	if err != nil {
		return err
	}
	var offline string
	for _, p := range list {
		if p.Device != device {
			continue
		}
		if p.Online {
			return nil
		}
		offline = p.Keyboard
	}
	if offline != "" {
		return fmt.Errorf("%s's Bluetooth keyboard, %s, is offline.", device, offline)
	}
	return fmt.Errorf("No Bluetooth keyboard is paired with %s. Pair one with bluetooth_pair.", device)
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

// modifiers are the keys a key press may hold down first.
var modifiers = []string{"ctrl", "shift", "alt", "cmd"}

// keyPress is a key, such as "ctrl+a", pressed and let go: its modifiers go
// down first and come up last.
func keyPress(key string) ([]control.Input, error) {
	names := strings.Split(strings.TrimSpace(key), "+")
	if names[len(names)-1] == "" {
		return nil, errors.New("key is missing.")
	}
	for _, m := range names[:len(names)-1] {
		if !slices.Contains(modifiers, m) {
			return nil, fmt.Errorf("There is no modifier called %s.", m)
		}
	}
	var inputs []control.Input
	for _, name := range names {
		inputs = append(inputs, control.Input{Key: &control.Key{Name: name, Down: true}})
	}
	for _, name := range slices.Backward(names) {
		inputs = append(inputs, control.Input{Key: &control.Key{Name: name}})
	}
	return inputs, nil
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
