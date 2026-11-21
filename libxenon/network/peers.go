package network

import (
	"context"
	"net/netip"
	"time"
)

// Peer is another device on this network.
type Peer struct {
	Name     string     // e.g. "pixel"
	IP       netip.Addr // its address on the network, e.g. 100.64.0.4
	OS       string     // as the peer reports it (Hostinfo.OS), e.g. "macOS", "android"; for icons only
	Online   bool       // connected to the server right now
	LastSeen time.Time  // when it was last online; zero while online
}

// Peers lists the other devices on this network.
func (n *Node) Peers(ctx context.Context) ([]Peer, error) {
	lc, err := n.ts.LocalClient()
	if err != nil {
		return nil, err
	}
	status, err := lc.Status(ctx)
	if err != nil {
		return nil, err
	}

	var peers []Peer
	for _, p := range status.Peer {
		peers = append(peers, Peer{
			Name:     shortName(status, p.DNSName),
			IP:       p.TailscaleIPs[0],
			OS:       p.OS,
			Online:   p.Online,
			LastSeen: p.LastSeen,
		})
	}
	return peers, nil
}
