package chats

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

const (
	// catchUpWait bounds catching up with one peer.
	catchUpWait = time.Minute

	// turnEndWait bounds how long a device waits for a turn it stopped to
	// end, as it leaves the network or deletes the chat.
	turnEndWait = 10 * time.Second
)

// Join keeps the chats in sync with the linked peers until ctx ends, and
// makes them Ready once caught up with the peers online now, so a message
// one of them answered meanwhile isn't answered twice. Call it before
// node.Serve.
func (c *Chats) Join(ctx context.Context, node *network.Node) {
	behind := map[string]bool{}
	if peers, err := node.Peers(ctx); err == nil {
		for _, p := range peers {
			if p.Online {
				behind[p.Name] = true
			}
		}
	}
	c.mu.Lock()
	c.node, c.behind = node, behind
	c.mu.Unlock()
	if len(behind) == 0 {
		c.Ready()
	}
	time.AfterFunc(catchUpWait, c.Ready) // in case a peer never links

	node.Handle("copies", heard(ctx, c.catchUpWith))
	node.Handle("chats", heard(ctx, c.catchUpTheOldWay))
	node.Handle("chat", heard(ctx, c.hear))
	node.Handle("step", heard(ctx, func(_ context.Context, _ string, s step) { c.config.Tell("step", s) }))
	node.OnLink(c.linked, c.unlinked)
}

// heard decodes each message of a link into a T for handle, with a context
// that bounds catching up.
func heard[T any](ctx context.Context, handle func(ctx context.Context, from string, v T)) func(string, json.RawMessage) {
	return func(from string, body json.RawMessage) {
		var v T
		if json.Unmarshal(body, &v) != nil {
			return
		}
		ctx, cancel := context.WithTimeout(ctx, catchUpWait)
		defer cancel()
		handle(ctx, from, v)
	}
}

// linked sends a peer whose link just opened this device's copy of every
// chat, to catch up with.
func (c *Chats) linked(peer string) {
	// A device on an older xenon waits for a bare list to start answering;
	// an empty one leaves its chats alone.
	c.joined().Send(peer, "chats", []Summary{})
	if all, err := c.summaries(context.Background()); err == nil {
		c.joined().Send(peer, "copies", Copies{Protocol: protocol, Chats: all})
	}
}

// unlinked forgets what a peer whose link closed said it runs, and stops
// waiting to catch up with it.
func (c *Chats) unlinked(peer string) {
	c.forgetStatuses(peer)
	c.caughtUpWith(peer)
}

// catchUpWith catches up with the copies a peer sent as their link opened.
func (c *Chats) catchUpWith(ctx context.Context, peer string, theirs Copies) {
	if !c.outdatedPeer(peer, theirs.Protocol) {
		c.catchUpAll(ctx, c.joined(), peer, theirs.Chats)
	}
	c.caughtUpWith(peer)
}

// catchUpTheOldWay hears the bare list a device on an older xenon sends as
// their link opens, which is all it sends, and leaves its chats apart. A
// device on this xenon sends an empty one first, for those.
func (c *Chats) catchUpTheOldWay(_ context.Context, peer string, theirs []Summary) {
	if len(theirs) > 0 {
		c.outdatedPeer(peer, 0)
		c.caughtUpWith(peer)
	}
}

// outdatedPeer reports whether peer, which tells of the chats in the
// protocol version given, syncs them the old way, and keeps which it does.
func (c *Chats) outdatedPeer(peer string, version int) bool {
	old := version < protocol
	c.mu.Lock()
	was := c.outdated[peer]
	c.outdated[peer] = old
	c.mu.Unlock()
	if old && !was {
		log.Printf("chats: %s runs an older xenon; its chats stay apart until it updates", peer)
	}
	return old
}

// isOutdated reports whether peer last told of the chats the old way.
func (c *Chats) isOutdated(peer string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.outdated[peer]
}

// caughtUpWith makes the chats Ready once no peer online at Join is left
// to catch up with.
func (c *Chats) caughtUpWith(peer string) {
	c.mu.Lock()
	delete(c.behind, peer)
	none := len(c.behind) == 0
	c.mu.Unlock()
	if none {
		c.Ready()
	}
}

// Leave has the peers online take this device's chats before signOut, as
// the chats are the network's and no device keeps them when it goes.
func (c *Chats) Leave(ctx context.Context, anyway bool, signOut func() error) error {
	c.setLeaving(true)
	err := c.handOver(ctx, anyway)
	if err == nil && !anyway {
		err = c.nothingWaits(ctx)
	}
	if err == nil && signOut() != nil {
		err = &words.Word{Key: "leave.couldnt_sign_out"}
	}
	if err != nil {
		c.setLeaving(false)
		c.ring() // a message may have waited while the device was leaving
		return err
	}
	return c.Close()
}

// nothingWaits fails if a message waits here, as one sent just before the
// device began leaving.
func (c *Chats) nothingWaits(ctx context.Context) error {
	var queued int64
	if err := c.db.WithContext(ctx).Model(&Queued{}).Count(&queued).Error; err != nil {
		return err
	}
	if queued > 0 {
		return errAnswering
	}
	return nil
}

var (
	errLeaving   error = &words.Word{Key: "chat.device_leaving"}
	errAnswering error = &words.Word{Key: "leave.busy"}
	// For a device on an older xenon, which has no word for it, so plain.
	errUpdate = errors.New("update xenon to use this device's chats")
)

// handOver has each peer online catch up with this device, after stopping
// any turn it runs.
func (c *Chats) handOver(ctx context.Context, anyway bool) error {
	if !anyway {
		if c.runningAny() {
			return errAnswering
		}
		if err := c.nothingWaits(ctx); err != nil {
			return err
		}
	}
	stopping, cancel := context.WithTimeout(ctx, turnEndWait)
	c.stopAndWait(stopping, "") // so the peers take what it stores as it ends
	cancel()
	node := c.joined()
	var online []string
	if node != nil {
		online = node.Linked()
	}
	if len(online) == 0 {
		if anyway {
			return nil
		}
		return &words.Word{Key: "leave.no_one_online"}
	}
	all, err := c.summaries(ctx)
	if err != nil {
		return err
	}
	var mu sync.Mutex
	var errs []error
	each(online, func(peer string) {
		if err := node.Call(ctx, peer, "POST", "/chats/pull", Copies{Protocol: protocol, Chats: all}, nil); err != nil {
			mu.Lock()
			errs = append(errs, err)
			mu.Unlock()
		}
	})
	if len(errs) > 0 && !anyway {
		return &words.Word{Key: "leave.not_copied"}
	}
	return nil
}

func (c *Chats) setLeaving(leaving bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.leaving = leaving
}

// joined is the node this device's chats joined, or nil before Join.
func (c *Chats) joined() *network.Node {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.node
}

// labelOf is what people call device, or its name while this device is off
// the network.
func (c *Chats) labelOf(device string) string {
	if node := c.joined(); node != nil {
		return node.Label(device)
	}
	return device
}

// each calls do for every peer at once, and waits for them all.
func each(peers []string, do func(peer string)) {
	var wg sync.WaitGroup
	for _, peer := range peers {
		wg.Go(func() { do(peer) })
	}
	wg.Wait()
}
