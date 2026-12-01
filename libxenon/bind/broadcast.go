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
// isn't in front. A doorbell nearby wakes xenon back onto the network, and
// a keyboard of the network brings both back as its person would: it opens
// xenon from Spotlight; xenon, asked for its screen, offers the broadcast's
// sheet, and the keyboard taps Start Sharing.

// The waits of bringing xenon on an iPhone to the front.
const (
	searchWait = 500 * time.Millisecond // Spotlight sliding down, or finding xenon
	onlineWait = 15 * time.Second       // xenon, opened, answering in front
)

var (
	spotlight   = keys("cmd+space")
	searchXenon = []control.Input{{Text: "xenon"}}
	openTopHit  = keys("enter")
	// Where the keyboard's pointer taps the sheet's Start Sharing, as 0..1
	// of the screen, just below the middle on iPhones with and without a
	// notch.
	startSharing = tap(0.5, 0.6)
)

// pausable says whether device, among devices, is an iPhone or iPad, whose
// xenon iOS pauses. A device's platform is in its state only while it is
// online, but its OS always shows.
func pausable(device string, devices []network.Peer) bool {
	i := slices.IndexFunc(devices, func(p network.Peer) bool { return p.Name == device })
	return i >= 0 && (devices[i].OS == "iOS" || devices[i].State.Platform == network.IOS)
}

// broadcastable says whether device is an iPhone or iPad that a Bluetooth
// keyboard among devices can bring the screen of up.
func broadcastable(device string, devices []network.Peer) bool {
	return pausable(device, devices) && slices.ContainsFunc(devices, func(p network.Peer) bool { return slices.Contains(p.State.BuddyFor, device) })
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

// wake brings xenon back on device, an iPhone whose xenon doesn't answer,
// so a chat it thinks for reaches it: a doorbell wakes it, and its
// keyboard, when it has one, opens it, as iOS soon pauses xenon again
// behind other apps. One it can't wake is left to the chat's own handing on.
func (x *Xenon) wake(ctx context.Context, device string) {
	devices, err := x.everyone(ctx)
	switch {
	case err != nil || !pausable(device, devices) || x.answers(device):
	case broadcastable(device, devices):
		x.openXenon(ctx, device, devices)
	default:
		x.ring(ctx, device, devices)
	}
}

// ring rings the doorbells of devices for device, the nearest first, until
// one answers: xenon there is awake then. With no doorbell, only its person
// can open it, which the error says at once.
func (x *Xenon) ring(ctx context.Context, device string, devices []network.Peer) error {
	buddy, _, err := x.controlNow()
	if err != nil {
		return err
	}
	me, err := x.selfName()
	if err != nil {
		return err
	}
	err = &words.Word{Key: "watching.open_xenon", Args: words.Args{"device": device}}
	for _, bell := range control.Doorbells(me, device, devices) {
		if err = buddy.Ring(ctx, device, bell); err == nil {
			return nil
		}
	}
	return err
}

// openXenon brings xenon on device, among devices, to the front, unless it
// is there already: a doorbell wakes it, and its keyboard opens it from
// Spotlight.
func (x *Xenon) openXenon(ctx context.Context, device string, devices []network.Peer) error {
	if x.inFront(device) {
		return nil
	}
	if !x.answers(device) {
		if err := x.ring(ctx, device, devices); err != nil {
			return err
		}
	}
	_, controller, err := x.controlNow()
	if err != nil {
		return err
	}
	tookIt, err := x.pressOn(ctx, device, spotlight)
	if tookIt {
		defer controller.Release(device) // the model on the iPhone presses next, through the same keyboard
	}
	if err != nil {
		return err
	}
	for _, next := range [][]control.Input{searchXenon, openTopHit} {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(searchWait):
		}
		if _, err := x.pressOn(ctx, device, next); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, onlineWait)
	defer cancel()
	if x.waitUntil(ctx, func() bool { return x.inFront(device) }) != nil {
		return &words.Word{Key: "watching.locked", Args: words.Args{"device": device}}
	}
	return nil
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
