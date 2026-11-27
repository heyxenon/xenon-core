package chats

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/network"
)

const (
	// peerWait bounds a call to a peer that has no deadline of its own, so
	// one that is away doesn't hold up this device for long.
	peerWait = 30 * time.Second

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

// peers is how this device reaches the others: over the network, on the
// port every device answers on.
type peers struct {
	node   *network.Node
	client *http.Client
	port   uint16
	life   context.Context // ends when the device leaves or closes
	online map[string]bool // the peers that were online when last seen; guarded by Chats.mu
}

// Join keeps the chats in sync with the peers, reached on port, until ctx
// ends, and makes the chats Ready once it has caught up with those online.
func (c *Chats) Join(ctx context.Context, node *network.Node, port uint16) {
	net := &peers{node: node, client: node.HTTPClient(), port: port, life: ctx, online: map[string]bool{}}
	c.mu.Lock()
	c.net = net
	c.mu.Unlock()
	go func() {
		c.catchUpFirst(net)
		c.Ready()
		c.keepUp(net)
	}()
}

// catchUpFirst catches up with each peer online as this device joins.
func (c *Chats) catchUpFirst(net *peers) {
	ctx, cancel := context.WithTimeout(net.life, catchUpWait)
	defer cancel()
	list, err := net.node.Peers(ctx)
	if err != nil {
		return
	}
	var online []string
	c.mu.Lock()
	for _, p := range list {
		if p.Online {
			online = append(online, p.Name)
			net.online[p.Name] = true // so SeePeers doesn't catch up with it again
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
	net := c.net
	var was map[string]bool
	if net != nil {
		// A copy, so this goroutine reads online and was alone.
		was, net.online = net.online, maps.Clone(online)
	}
	c.mu.Unlock()
	if net == nil {
		return
	}

	for peer := range online {
		if !was[peer] {
			go c.pullFrom(net.life, peer)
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
func (c *Chats) keepUp(net *peers) {
	tick := time.NewTicker(catchUpEvery)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
		case <-net.life.Done():
			return
		}
		_, online := c.onlinePeers()
		for _, peer := range online {
			c.pullFrom(net.life, peer)
		}
	}
}

// Leave hands this device's chats to the peers online before signOut takes
// it off the network for good and chats.db closes; unless anyway, it
// refuses while a turn runs or messages wait here, or when no peer takes
// the chats, and on any failure the device goes on as before.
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
	net, online := c.onlinePeers()
	if len(online) == 0 {
		if anyway {
			return nil
		}
		return &words.Word{Key: "leave.no_one_online"}
	}
	var mu sync.Mutex
	var errs []error
	each(online, func(peer string) {
		if err := net.call(ctx, peer, "POST", "/chats/pull", nil, nil); err != nil {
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
	if c.net == nil {
		return nil, nil
	}
	var names []string
	for peer := range c.net.online {
		names = append(names, peer)
	}
	return c.net, names
}

// call calls peer's chats at path, sending in as JSON unless it is nil and
// reading the answer into out unless it is nil.
func (p *peers) call(ctx context.Context, peer, method, path string, in, out any) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, peerWait)
		defer cancel()
	}
	var body io.Reader
	if in != nil {
		sent, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(sent)
	}
	req, err := http.NewRequestWithContext(ctx, method, fmt.Sprintf("http://%s:%d%s", peer, p.port, path), body)
	if err != nil {
		return err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		why, _ := io.ReadAll(resp.Body)
		return &refusal{peer: peer, why: strings.TrimSpace(string(why))}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// refusal is a peer's answer that it couldn't do what a call asked.
type refusal struct {
	peer, why string
}

// Error is the peer's word as it is, for the app to say, or else its plain
// answer with its name.
func (r *refusal) Error() string {
	if words.Of(r.why) != nil {
		return r.why
	}
	return r.peer + ": " + r.why
}

// each calls do for every peer at once, and waits for them all.
func each(peers []string, do func(peer string)) {
	var wg sync.WaitGroup
	for _, peer := range peers {
		wg.Go(func() { do(peer) })
	}
	wg.Wait()
}
