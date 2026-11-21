package network

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"time"

	"tailscale.com/ipn"
)

// Peer is another device on this network.
type Peer struct {
	Name     string     // e.g. "pixel"
	IP       netip.Addr // its address on the network, e.g. 100.64.0.4
	OS       string     // as the peer reports it (Hostinfo.OS), e.g. "macOS", "android"; for icons only
	Online   bool       // connected to the server right now
	LastSeen time.Time  // when the server last saw it; only meaningful while offline
}

// Peers lists the other devices on this network, sorted by name.
func (n *Node) Peers(ctx context.Context) ([]Peer, error) {
	status, err := n.lc.Status(ctx)
	if err != nil {
		return nil, err
	}

	peers := make([]Peer, 0, len(status.Peer))
	for _, p := range status.Peer {
		peers = append(peers, Peer{
			Name:     shortName(status, p.DNSName),
			IP:       p.TailscaleIPs[0],
			OS:       p.OS,
			Online:   p.Online,
			LastSeen: p.LastSeen,
		})
	}
	slices.SortFunc(peers, func(a, b Peer) int { return strings.Compare(a.Name, b.Name) })
	return peers, nil
}

// OnPeers calls changed with the peer list now, and again every time it
// changes: a device joins, leaves, goes online or offline. It returns at
// once; changed runs in the background until the node is closed.
func (n *Node) OnPeers(changed func([]Peer)) {
	go n.watchPeers(changed)
}

// watchPeers runs until the node is closed: the stream only fails then.
func (n *Node) watchPeers(changed func([]Peer)) error {
	// The server pushes every peer change down this stream, so there is
	// nothing to poll. Open it first so no change slips in before we listen.
	watcher, err := n.lc.WatchIPNBus(n.life, ipn.NotifyPeerChanges)
	if err != nil {
		return err
	}
	defer watcher.Close()

	peers, err := n.Peers(n.life)
	if err != nil {
		return err
	}
	changed(peers)

	for {
		msg, err := watcher.Next()
		if err != nil {
			return err
		}
		// The stream also carries news that isn't about peers; skip it.
		if len(msg.PeersChanged) == 0 && len(msg.PeersRemoved) == 0 {
			continue
		}
		now, err := n.Peers(n.life)
		if err != nil {
			return err
		}
		// A peer can change in ways Peer doesn't show (its route, its keys).
		if !slices.Equal(now, peers) {
			peers = now
			changed(peers)
		}
	}
}
