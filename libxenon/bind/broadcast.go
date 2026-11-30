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
// person would, with Full Keyboard Access on: it opens xenon by Spotlight,
// and xenon, asked for its screen, offers the broadcast, which the keyboard
// starts.

// The waits of bringing an iPhone's screen up by its keyboard.
const (
	searchWait = time.Second      // Spotlight opening, and finding xenon as its name is typed
	onlineWait = 15 * time.Second // xenon, opened, coming back on the network
	offerWait  = 3 * time.Second  // a running broadcast's picture showing, or the sheet xenon offers sliding up
)

// startKeys start the broadcast on iOS's sheet, its Start Broadcast button
// being the first in Full Keyboard Access's focus order.
var startKeys = []string{"tab", "space"}

// broadcastable says whether device is an iPhone or iPad that a Bluetooth
// keyboard of the network can bring the screen of up. Its platform is in its
// state only while online, but its OS always shows.
func (x *Xenon) broadcastable(ctx context.Context, device string) bool {
	peers, err := x.peers(ctx)
	if err != nil {
		return false
	}
	i := slices.IndexFunc(peers, func(p network.Peer) bool { return p.Name == device })
	if i < 0 {
		return false
	}
	keyboard := slices.ContainsFunc(append(peers, network.Peer{State: x.ownState()}), func(p network.Peer) bool {
		return slices.Contains(p.State.BuddyFor, device)
	})
	return keyboard && peers[i].OS == "iOS"
}

// answers says whether xenon on device answers now. The network still lists
// an iPhone whose xenon iOS paused as online for minutes, but the link to it
// closes within seconds.
func (x *Xenon) answers(device string) bool {
	node, err := x.node()
	return err == nil && slices.Contains(node.Linked(), device)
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

// openXenon opens xenon on device by its keyboard, unless it answers
// already, and returns once it does.
func (x *Xenon) openXenon(ctx context.Context, device string) error {
	if x.answers(device) {
		return nil
	}
	for _, step := range [][]control.Input{keys("cmd+space"), nil, {{Text: "xenon"}}, nil, keys("enter")} {
		if step == nil {
			time.Sleep(searchWait)
			continue
		}
		if err := x.pressForTool(ctx, device, step); err != nil {
			return err
		}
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
// its screen. A press that fails leaves the watch waiting for its person.
func (x *Xenon) startBroadcast(ctx context.Context, device string) {
	for _, key := range startKeys {
		if x.pressForTool(ctx, device, keys(key)) != nil {
			return
		}
	}
}

// keys is key pressed and let go; the keys here are all known ones.
func keys(key string) []control.Input {
	inputs, _ := control.KeyPress(key)
	return inputs
}
