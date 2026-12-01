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

// The waits of bringing xenon on an iPhone to the front.
const (
	listWait   = 500 * time.Millisecond // Notification Center sliding down
	frontWait  = 2 * time.Second        // xenon coming to the front from its notification
	onlineWait = 15 * time.Second       // xenon, opened, answering in front
)

var (
	// notificationCenter opens Notification Center,
	// whether or not a Focus held the notification back from a banner.
	notificationCenter = keys("globe+n")
	// Where the keyboard's pointer taps, as 0..1 of the screen, on iPhones
	// with and without a notch: the top notification, which is xenon's
	// newest, or the summary a Focus holds it in, which that tap opens, and
	// then xenon's below it; and the sheet's Start Sharing, just below the
	// middle.
	topNotification  = tap(0.5, 0.41)
	heldNotification = tap(0.5, 0.53)
	startSharing     = tap(0.5, 0.6)
)

// broadcastable says whether device is an iPhone or iPad that a Bluetooth
// keyboard among devices can bring the screen of up. A device's platform is
// in its state only while it is online, but its OS always shows.
func broadcastable(device string, devices []network.Peer) bool {
	i := slices.IndexFunc(devices, func(p network.Peer) bool { return p.Name == device })
	if i < 0 || devices[i].OS != "iOS" && devices[i].State.Platform != network.IOS {
		return false
	}
	return slices.ContainsFunc(devices, func(p network.Peer) bool { return slices.Contains(p.State.BuddyFor, device) })
}

// answers says whether xenon on device answers now, as it does on this
// device. The network still lists an iPhone whose xenon iOS paused as online
// for minutes, but the link to it closes within seconds.
func (x *Xenon) answers(device string) bool {
	node, err := x.node()
	return err == nil && (device == node.Name || slices.Contains(node.Linked(), device))
}

// inFront says whether xenon on device answers and is the app in front,
// where iOS lets it offer its broadcast: a paused xenon doesn't answer, and
// one iOS keeps running behind other apps can't offer it.
func (x *Xenon) inFront(device string) bool {
	node, err := x.node()
	return err == nil && x.answers(device) && node.StateOf(device).Front
}

// bringUp gets device ready to show its screen by its keyboard when it is an
// iPhone that may need it: it opens xenon there if it doesn't answer,
// and returns start, which starts the broadcast xenon offers once a watch
// asked for its screen; start is nil for any other device.
func (x *Xenon) bringUp(ctx context.Context, device string) (start func(context.Context), err error) {
	devices, err := x.everyone(ctx)
	if err != nil {
		return nil, err
	}
	if !broadcastable(device, devices) {
		return nil, nil
	}
	if err := x.openXenon(ctx, device, devices); err != nil {
		return nil, err
	}
	return func(ctx context.Context) { x.startBroadcast(ctx, device) }, nil
}

// wake opens xenon on device through its keyboard's doorbell when it is an
// iPhone that has one, so a chat it thinks for reaches it. One it can't wake
// is left to the chat's own handing on.
func (x *Xenon) wake(ctx context.Context, device string) {
	devices, err := x.everyone(ctx)
	if err == nil && broadcastable(device, devices) && control.Doorbell(device, devices) != "" {
		x.openXenon(ctx, device, devices)
	}
}

// openXenon brings xenon on device, among devices, to the front, unless it
// is there already. Its keyboard's doorbell wakes xenon to show a
// notification, and the keyboard opens it from Notification Center, where it
// is whether or not a Focus kept it from showing as a banner. With no doorbell to ring,
// only its person can open it, which the error says at once.
func (x *Xenon) openXenon(ctx context.Context, device string, devices []network.Peer) error {
	if x.inFront(device) {
		return nil
	}
	bell := control.Doorbell(device, devices)
	if bell == "" {
		return &words.Word{Key: "watching.open_xenon", Args: words.Args{"device": device}}
	}
	buddy, controller, err := x.controlNow()
	if err != nil {
		return err
	}
	if err := buddy.Ring(ctx, device, bell); err != nil {
		return err
	}
	tookIt, err := x.pressOn(ctx, device, notificationCenter)
	if tookIt {
		defer controller.Release(device) // the model on the iPhone presses next, through the same keyboard
	}
	if err != nil {
		return err
	}
	time.Sleep(listWait)
	if _, err := x.pressOn(ctx, device, topNotification); err != nil {
		return err
	}
	if !x.frontWithin(ctx, device, frontWait) {
		if _, err := x.pressOn(ctx, device, heldNotification); err != nil {
			return err
		}
	}
	if !x.frontWithin(ctx, device, onlineWait) {
		return &words.Word{Key: "watching.locked", Args: words.Args{"device": device}}
	}
	return nil
}

// frontWithin says whether xenon on device comes to the front within wait.
func (x *Xenon) frontWithin(ctx context.Context, device string, wait time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	return x.waitUntil(ctx, func() bool { return x.inFront(device) }) == nil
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
