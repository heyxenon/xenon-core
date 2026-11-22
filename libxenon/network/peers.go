package network

import (
	"context"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"time"

	"tailscale.com/ipn"
)

// Peer is another device on this network.
type Peer struct {
	Name     string
	IP       netip.Addr
	OS       string // e.g. "macOS"; for icons only
	Online   bool
	LastSeen time.Time // only meaningful while offline
	State    State     // what it told us; nil while offline
}

// Peers lists the other devices on this network, sorted by name.
func (n *Node) Peers(ctx context.Context) ([]Peer, error) {
	status, err := n.lc.Status(ctx)
	if err != nil {
		return nil, err
	}

	peers := make([]Peer, 0, len(status.Peer))
	for _, p := range status.Peer {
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

// OnPeers calls changed with the peers now and on every change. It returns
// at once; changed is called from a background goroutine.
func (n *Node) OnPeers(changed func([]Peer)) {
	go n.watchPeers(changed)
}

func (n *Node) watchPeers(changed func([]Peer)) error {
	// Open the stream before reading the list, so no change slips in between.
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
			return err // the node was closed
		}
		if len(msg.PeersChanged) == 0 && len(msg.PeersRemoved) == 0 {
			continue
		}
		now, err := n.Peers(n.life)
		if err != nil {
			return err
		}
		n.dropGone(peers, now)
		// A peer can change in ways Peer doesn't show, like its keys.
		if !reflect.DeepEqual(now, peers) {
			peers = now
			changed(peers)
		}
	}
}
