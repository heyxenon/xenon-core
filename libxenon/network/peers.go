package network

import (
	"context"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
)

// Peer is another device on this network.
type Peer struct {
	Name     string
	IP       netip.Addr
	OS       string // e.g. "macOS" or "iOS", known even while offline
	Online   bool
	LastSeen time.Time // only meaningful while offline
	State    State     // what it told us; empty while offline
}

// Peers lists the other devices on this network, sorted by name.
func (n *Node) Peers(ctx context.Context) ([]Peer, error) {
	status, err := n.lc.Status(ctx)
	if err != nil {
		return nil, err
	}

	peers := make([]Peer, 0, len(status.Peer))
	for _, p := range status.Peer {
		if len(p.TailscaleIPs) == 0 {
			continue // the server hasn't given it an address yet
		}
		if !n.owns(p) {
			continue
		}
		peer := Peer{
			Name:     shortName(n.suffix, p.DNSName),
			IP:       p.TailscaleIPs[0],
			OS:       p.OS,
			Online:   p.Online,
			LastSeen: p.LastSeen,
		}
		if peer.Online {
			peer.State = n.StateOf(peer.Name)
		}
		peers = append(peers, peer)
	}
	slices.SortFunc(peers, func(a, b Peer) int { return strings.Compare(a.Name, b.Name) })
	return peers, nil
}

// owns says whether p is this person's device, not a tagged service like the join service.
func (n *Node) owns(p *ipnstate.PeerStatus) bool {
	return p.UserID == n.network && !p.IsTagged()
}

// OnPeers calls changed with the peers now and on every change, also when
// one tells us its state or this device's own state changes. Call it once.
// It returns at once; changed is called from a background goroutine.
func (n *Node) OnPeers(changed func([]Peer)) {
	go func() { _ = n.watchPeers(changed) }()
}

func (n *Node) watchPeers(changed func([]Peer)) error {
	// Open the stream before reading the list, so no change slips in between.
	watcher, err := n.lc.WatchIPNBus(n.life, ipn.NotifyPeerChanges)
	if err != nil {
		return err
	}
	defer watcher.Close()
	// tsnetChanged is rung when tsnet says a peer changed. Next blocks, so
	// it can't sit in a select; this goroutine turns it into a channel.
	tsnetChanged := make(chan struct{}, 1)
	go func() {
		for {
			msg, err := watcher.Next()
			if err != nil {
				return // the node was closed
			}
			if len(msg.PeersChanged) > 0 || len(msg.PeersRemoved) > 0 {
				select {
				case tsnetChanged <- struct{}{}:
				default: // already told
				}
			}
		}
	}()

	peers, err := n.Peers(n.life)
	if err != nil {
		return err
	}
	n.agreeHost(peers)
	own := n.StateOf(n.Name)
	changed(peers)

	for {
		select {
		case <-tsnetChanged: // tsnet: a peer came, went or changed
		case <-n.table.stateArrived: // a peer told us its state, or ours changed
		case <-n.life.Done():
			return nil // the node was closed
		}
		now, err := n.Peers(n.life)
		if err != nil {
			return err
		}
		n.agreeHost(now)
		// A peer can change in ways Peer doesn't show, like its keys.
		if self := n.StateOf(n.Name); !reflect.DeepEqual(now, peers) || !reflect.DeepEqual(self, own) {
			peers, own = now, self
			changed(peers)
		}
	}
}

// AskWait is how long each device gets when every device is asked at once,
// so one away doesn't hold up the rest.
const AskWait = 3 * time.Second

// AskEach calls ask for each i below n at once, each within AskWait, and
// returns once all have answered or run out of time.
func AskEach(ctx context.Context, n int, ask func(ctx context.Context, i int)) {
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, AskWait)
			defer cancel()
			ask(ctx, i)
		})
	}
	wg.Wait()
}
