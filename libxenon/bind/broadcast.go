package bind

import (
	"context"
	"slices"
	"time"

	"github.com/heyxenon/xenon/libxenon/control"
	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/network"
)

// An iPhone shows its screen only through a broadcast that someone starts
// on it, and iOS pauses xenon there, taking it off the network, once it
// isn't in front. A device that is its Bluetooth keyboard does both as its
// person would: it rings the doorbell it serves, which wakes xenon to post a
// notification, and opens that; xenon, asked for its screen, offers the
// broadcast, which the keyboard starts.

// The waits of bringing an iPhone's screen up by its keyboard.
const (
	ringWait   = 2 * time.Second  // xenon waking and its notification showing
	onlineWait = 15 * time.Second // xenon, opened, coming back on the network
	offerWait  = 7 * time.Second  // past the sheet's 3-2-1 countdown, while Stop Sharing sits where Start Sharing was
)

// Where the keyboard's pointer taps, as 0..1 of the iPhone's screen, the
// same on iPhones with and without a notch: the banner xenon posts when its
// doorbell rings, at the top, and the broadcast sheet's Start Sharing, just
// below the middle. Full Keyboard Access focuses a different row of the
// sheet each time, so no key starts it every time.
var (
	openNotification = tap(0.5, 0.08)
	startSharing     = tap(0.5, 0.6)
)

// broadcastable says whether device, this one included, is an iPhone or iPad
// that a Bluetooth keyboard of the network can bring the screen of up. Its
// platform is in its state only while online, but its OS always shows.
func (x *Xenon) broadcastable(ctx context.Context, device string) bool {
	peers, err := x.peers(ctx)
	if err != nil {
		return false
	}
	me := network.Peer{State: x.ownState()}
	keyboard := slices.ContainsFunc(append(peers, me), func(p network.Peer) bool {
		return slices.Contains(p.State.BuddyFor, device)
	})
	if !keyboard {
		return false
	}
	if self, _ := x.selfName(); device == self {
		return me.State.Platform == network.IOS
	}
	i := slices.IndexFunc(peers, func(p network.Peer) bool { return p.Name == device })
	return i >= 0 && peers[i].OS == "iOS"
}

// answers says whether xenon on device answers now, as it does on this
// device. The network still lists an iPhone whose xenon iOS paused as online
// for minutes, but the link to it closes within seconds.
func (x *Xenon) answers(device string) bool {
	node, err := x.node()
	return err == nil && (device == node.Name || slices.Contains(node.Linked(), device))
}

// bringUp gets device ready to show its screen by its keyboard when it is an
// iPhone that may need it: it opens xenon there if it doesn't answer,
// and returns start, which starts the broadcast xenon offers once a watch
// asked for its screen; start is nil for any other device.
func (x *Xenon) bringUp(ctx context.Context, device string) (start func(context.Context), err error) {
	if !x.broadcastable(ctx, device) {
		return nil, nil
	}
	if err := x.openXenon(ctx, device); err != nil {
		return nil, err
	}
	return func(ctx context.Context) { x.startBroadcast(ctx, device) }, nil
}

// wake opens xenon on device by its keyboard when it is an iPhone that may
// need it, so a chat it thinks for reaches it. It lets go of device after,
// as the model there presses on it next, through the same keyboard.
func (x *Xenon) wake(ctx context.Context, device string) error {
	if !x.broadcastable(ctx, device) {
		return nil
	}
	defer x.letGoForTools(device)
	return x.openXenon(ctx, device)
}

// openXenon opens xenon on device by its keyboard, unless it answers
// already, and returns once it does.
func (x *Xenon) openXenon(ctx context.Context, device string) error {
	if x.answers(device) {
		return nil
	}
	if err := x.pressForTool(ctx, device, []control.Input{{Ring: true}}); err != nil {
		return err
	}
	time.Sleep(ringWait)
	if err := x.pressForTool(ctx, device, openNotification); err != nil {
		return err
	}
	end := time.Now().Add(onlineWait)
	for time.Now().Before(end) {
		if x.answers(device) {
			return nil
		}
		time.Sleep(time.Second)
	}
	return &words.Word{Key: "watching.locked", Args: words.Args{"device": device}}
}

// startBroadcast starts the broadcast xenon offers on device once asked for
// its screen. A tap that fails leaves the watch waiting for its person.
func (x *Xenon) startBroadcast(ctx context.Context, device string) {
	x.pressForTool(ctx, device, startSharing)
}

// tap is a finger, or an iPhone's pointer, down and up at x, y.
func tap(x, y float64) []control.Input {
	return []control.Input{
		{Touch: &control.Touch{X: x, Y: y, Down: true}},
		{Touch: &control.Touch{X: x, Y: y}},
	}
}

// keys is key pressed and let go; the keys here are all known ones.
func keys(key string) []control.Input {
	inputs, _ := control.KeyPress(key)
	return inputs
}
