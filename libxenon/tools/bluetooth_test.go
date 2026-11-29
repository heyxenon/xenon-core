package tools

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon/libxenon/control"
	"github.com/heyxenon/xenon/libxenon/network"
)

// The Bluetooth tools press only on a device whose keyboard is online, and
// not while this device is locked.
func TestBluetoothPressesOnlyWhenPaired(t *testing.T) {
	settle = 0
	phone := &fakeDevice{state: network.State{BuddyFor: []string{"tv"}, LinkedTo: "tv", ControlledBy: "phone"}}
	mac := &fakeDevice{state: network.State{BuddyFor: []string{"ipad"}}}
	session := fakeNetwork(t, []string{"phone", "mac"}, map[string]*fakeDevice{"phone": phone, "mac": mac})

	if got := call(t, session, "bluetooth_tap", map[string]any{"device": "tv", "x": 500, "y": 500}); got != "" {
		t.Fatal(got)
	}
	if got := call(t, session, "bluetooth_type", map[string]any{"device": "ipad", "text": "hi"}); got != "" {
		t.Fatal(got)
	}
	if got := call(t, session, "bluetooth_key", map[string]any{"device": "fridge", "key": "enter"}); got != "No Bluetooth keyboard is paired with fridge. Pair one with bluetooth_pair." {
		t.Errorf("an unpaired device gave %q", got)
	}
	phone.locked = true
	if got := call(t, session, "bluetooth_tap", map[string]any{"device": "tv", "x": 1, "y": 1}); got != errLocked.Error() {
		t.Errorf("a locked phone gave %q", got)
	}
	if want := []string{"press on tv", "press on ipad"}; !slices.Equal(phone.done(), want) {
		t.Errorf("the phone did %v, want %v", phone.done(), want)
	}
}

// A press shows the model the pressed device's screen when this device
// shows it, and says so when it doesn't.
func TestBluetoothPressShowsScreen(t *testing.T) {
	settle = 0
	phone := &fakeDevice{state: network.State{BuddyFor: []string{"tv", "ipad"}}, pictures: map[string][]byte{"tv": {0xff, 0xd8}}}
	session := fakeNetwork(t, []string{"phone"}, map[string]*fakeDevice{"phone": phone})

	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "bluetooth_key", Arguments: map[string]any{"device": "tv", "key": "home"}})
	if err != nil || res.IsError || len(res.Content) != 2 {
		t.Fatal(err, res)
	}
	if picture, ok := res.Content[1].(*mcp.ImageContent); !ok || picture.MIMEType != "image/jpeg" {
		t.Errorf("the tv's press gave %v", res.Content[1])
	}
	res, err = session.CallTool(t.Context(), &mcp.CallToolParams{Name: "bluetooth_key", Arguments: map[string]any{"device": "ipad", "key": "home"}})
	if err != nil || res.IsError {
		t.Fatal(err, res)
	}
	if got := firstText(res); got != `{"device":"ipad","screen":"not shown"}` {
		t.Errorf("the ipad's press gave %s", got)
	}
}

// bluetooth_status lists each paired device with its keyboard, whether that
// one is linked to it, and who controls through it.
func TestBluetoothStatus(t *testing.T) {
	phone := &fakeDevice{state: network.State{BuddyFor: []string{"tv"}, LinkedTo: "tv", ControlledBy: "mac"}}
	mac := &fakeDevice{state: network.State{BuddyFor: []string{"ipad"}}}
	session := fakeNetwork(t, []string{"phone", "mac"}, map[string]*fakeDevice{"phone": phone, "mac": mac})
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "bluetooth_status"})
	if err != nil || res.IsError {
		t.Fatal(err, res)
	}
	var got pairings
	if err := json.Unmarshal([]byte(firstText(res)), &got); err != nil {
		t.Fatal(err)
	}
	want := []pairing{
		{Device: "tv", Keyboard: "phone", Online: true, Linked: true, ControlledBy: "mac"},
		{Device: "ipad", Keyboard: "mac", Online: true},
	}
	if !slices.Equal(got.Pairings, want) {
		t.Errorf("got %+v, want %+v", got.Pairings, want)
	}
}

func TestKeyPress(t *testing.T) {
	inputs, err := keyPress("ctrl+shift+t")
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, in := range inputs {
		if in.Key.Down {
			said = append(said, in.Key.Name+" down")
		} else {
			said = append(said, in.Key.Name+" up")
		}
	}
	if want := []string{"ctrl down", "shift down", "t down", "t up", "shift up", "ctrl up"}; !slices.Equal(said, want) {
		t.Errorf("ctrl+shift+t pressed %v", said)
	}
	if _, err := keyPress("hyper+a"); err == nil || err.Error() != "There is no modifier called hyper." {
		t.Errorf("hyper+a gave %v", err)
	}
	if _, err := keyPress("volumeUp"); err != nil {
		t.Errorf("volumeUp gave %v", err)
	}
}

func TestSwipe(t *testing.T) {
	inputs := swipe(bluetoothSwipeArgs{FromX: 0, FromY: 1000, ToX: 800, ToY: 200})
	first, last := inputs[0].Touch, inputs[len(inputs)-1].Touch
	if len(inputs) != swipeSteps+2 || !first.Down || last.Down || *last != (control.Touch{X: 0.8, Y: 0.2}) {
		t.Errorf("the swipe went %v … %v in %d inputs", *first, *last, len(inputs))
	}
}
