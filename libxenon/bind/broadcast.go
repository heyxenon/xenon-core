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
// isn't in front. A keyboard of the network brings both back as its person
// would: it rings the doorbell it serves, which wakes xenon to show a
// notification, and taps that; xenon, asked for its screen, offers the
// broadcast's sheet, and the keyboard taps Start Sharing.

// onlineWait is how long xenon, opened from its notification, takes to come
// back on the network.
const onlineWait = 15 * time.Second

// Where the keyboard's pointer taps, as 0..1 of the screen, on iPhones with
// and without a notch: the banner of xenon's notification, at the top, and
// the sheet's Start Sharing, just below the middle.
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

// doorbellFor names the online keyboard of device that serves a doorbell,
// this device included, or "" when none does.
func (x *Xenon) doorbellFor(ctx context.Context, device string) string {
	peers, err := x.peers(ctx)
	if err != nil {
		return ""
	}
	self, _ := x.selfName()
	for _, p := range append(peers, network.Peer{Name: self, Online: true, State: x.ownState()}) {
		if p.Online && p.State.Doorbell && slices.Contains(p.State.BuddyFor, device) {
			return p.Name
		}
	}
	return ""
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

// wake opens xenon on device through its keyboard's doorbell when it is an
// iPhone that has one, so a chat it thinks for reaches it. One it can't wake
// is left to the chat's own handing on.
func (x *Xenon) wake(ctx context.Context, device string) {
	if x.broadcastable(ctx, device) && x.doorbellFor(ctx, device) != "" {
		x.openXenon(ctx, device)
	}
}

// openXenon opens xenon on device, unless it answers already, and returns
// once it does: through the doorbell of its keyboard when one serves it,
// else as its person opens it.
func (x *Xenon) openXenon(ctx context.Context, device string) error {
	if x.answers(device) {
		return nil
	}
	notOpened := &words.Word{Key: "watching.open_xenon", Args: words.Args{"device": device}}
	if bell := x.doorbellFor(ctx, device); bell != "" {
		if err := x.ring(ctx, device, bell); err != nil {
			return err
		}
		if err := x.pressOnce(ctx, device, openNotification); err != nil {
			return err
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, onlineWait)
		defer cancel()
		notOpened = &words.Word{Key: "watching.locked", Args: words.Args{"device": device}}
	}
	if x.waitUntil(ctx, func() bool { return x.answers(device) }) != nil {
		return notOpened
	}
	return nil
}

// ring rings the doorbell bell serves for device, and returns once xenon
// there, woken, shows its notification.
func (x *Xenon) ring(ctx context.Context, device, bell string) error {
	buddy, _, err := x.controlNow()
	if err != nil {
		return err
	}
	return buddy.Ring(ctx, device, bell)
}

// startBroadcast taps Start Sharing once device offers its broadcast's
// sheet, until ctx ends. A tap that fails leaves the watch waiting for its
// person.
func (x *Xenon) startBroadcast(ctx context.Context, device string) {
	node, err := x.node()
	if err != nil {
		return
	}
	if x.waitUntil(ctx, func() bool { return node.StateOf(device).Offering }) == nil {
		x.pressForTool(ctx, device, startSharing)
	}
}

// waitUntil returns nil once ok holds, checking again at each change of the
// network, or ctx's error once it ends first.
func (x *Xenon) waitUntil(ctx context.Context, ok func() bool) error {
	node, err := x.node()
	if err != nil {
		return err
	}
	for {
		changed := node.Changed()
		if ok() {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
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
