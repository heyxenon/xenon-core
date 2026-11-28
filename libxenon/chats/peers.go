package chats

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/network"
)

const (
	// catchUpWait bounds catching up with one peer.
	catchUpWait = time.Minute

	// turnEndWait bounds how long a device leaving the network waits for
	// the turn it stopped to end.
	turnEndWait = 10 * time.Second

	// catchUpEvery is how often a device catches up with every peer online,
	// in case news of a change went astray. Each catch-up lists every chat;
	// listing only those changed since would cost a phone less.
	catchUpEvery = 2 * time.Minute
)

// peers are the other devices as this device's chats know them since Join.
type peers struct {
	node   *network.Node
	life   context.Context // ends when the device leaves or closes
	online map[string]bool // the peers that were online when last seen; guarded by Chats.mu
}

// Join keeps the chats in sync with the peers until ctx ends, and makes the
// chats Ready once it has caught up with those online.
func (c *Chats) Join(ctx context.Context, node *network.Node) {
	peers := &peers{node: node, life: ctx, online: map[string]bool{}}
	c.mu.Lock()
	c.peers = peers
	c.mu.Unlock()
	go func() {
		c.catchUpFirst(peers)
		c.Ready()
		c.keepUp(peers)
	}()
}

// catchUpFirst catches up with each peer online as this device joins.
func (c *Chats) catchUpFirst(peers *peers) {
	ctx, cancel := context.WithTimeout(peers.life, catchUpWait)
	defer cancel()
	list, err := peers.node.Peers(ctx)
	if err != nil {
		return
	}
	var online []string
	c.mu.Lock()
	for _, p := range list {
		if p.Online {
			online = append(online, p.Name)
			peers.online[p.Name] = true // so SeePeers doesn't catch up with it again
		}
	}
	c.mu.Unlock()
	each(online, func(peer string) { c.pullFrom(ctx, peer) })
}

// SeePeers catches up with each peer in list that came online, and forgets
// what each one that went away said it was running.
func (c *Chats) SeePeers(list []network.Peer) {
	online := map[string]bool{}
	for _, p := range list {
		if p.Online {
			online[p.Name] = true
		}
	}
	c.mu.Lock()
	peers := c.peers
	var was map[string]bool
	if peers != nil {
		// A copy, so this goroutine reads online and was alone.
		was, peers.online = peers.online, maps.Clone(online)
	}
	c.mu.Unlock()
	if peers == nil {
		return
	}

	for peer := range online {
		if !was[peer] {
			go c.pullFrom(peers.life, peer)
		}
	}
	for peer := range was {
		if !online[peer] {
			c.forgetStatuses(peer)
		}
	}
}

// keepUp catches up with every peer online, every catchUpEvery, until the
// device leaves or closes.
func (c *Chats) keepUp(peers *peers) {
	tick := time.NewTicker(catchUpEvery)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
		case <-peers.life.Done():
			return
		}
		_, online := c.onlinePeers()
		for _, peer := range online {
			c.pullFrom(peers.life, peer)
		}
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
	c.stopRunning(stopping) // so the peers take what it stores as it ends
	cancel()
	peers, online := c.onlinePeers()
	if len(online) == 0 {
		if anyway {
			return nil
		}
		return &words.Word{Key: "leave.no_one_online"}
	}
	var mu sync.Mutex
	var errs []error
	each(online, func(peer string) {
		if err := peers.node.Call(ctx, peer, "POST", "/chats/pull", nil, nil); err != nil {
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

// onlinePeers names the peers online, or none before Join.
func (c *Chats) onlinePeers() (*peers, []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.peers == nil {
		return nil, nil
	}
	var names []string
	for peer := range c.peers.online {
		names = append(names, peer)
	}
	return c.peers, names
}

// each calls do for every peer at once, and waits for them all.
func each(peers []string, do func(peer string)) {
	var wg sync.WaitGroup
	for _, peer := range peers {
		wg.Go(func() { do(peer) })
	}
	wg.Wait()
}
