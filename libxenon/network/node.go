// Package network puts this device on the xenon network.
//
// It runs a whole Tailscale node inside the app (tsnet), joined to xenon's
// own control server (Headscale) instead of Tailscale's.
package network

import (
	"context"
	"net/netip"
	"strings"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/envknob"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
)

// Node is this device, joined.
type Node struct {
	Name string     // short name on the network, e.g. "mac"
	IP   netip.Addr // its address on the network, e.g. 100.64.0.3

	ts   *tsnet.Server
	lc   *local.Client   // asks the running node about itself and its peers
	life context.Context // ends when the node is closed; stops its listeners
	end  context.CancelFunc
}

// Up joins the network and returns once this device has an address.
//
// authKey comes from the join service and is only used the first time:
// after that the device is remembered in c.Dir and a new key is ignored, so
// pass "" on later runs, and start from an empty c.Dir to use a new key.
func Up(ctx context.Context, c Config, authKey string) (*Node, error) {
	// Printing is fine; uploading our logs to Tailscale Inc is not.
	envknob.SetNoLogsNoSupport()

	ts := &tsnet.Server{
		ControlURL: c.ControlURL,
		Hostname:   c.Hostname,
		Dir:        c.Dir,
		AuthKey:    authKey,
	}

	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.JoinSeconds)*time.Second)
	defer cancel()
	status, err := ts.Up(ctx)
	if err != nil {
		ts.Close()
		return nil, err
	}

	// The server may rename us ("test" -> "test-1") if the name is taken,
	// so read the name back.
	ip4, _ := ts.TailscaleIPs()
	lc, err := ts.LocalClient()
	if err != nil {
		ts.Close()
		return nil, err
	}
	life, end := context.WithCancel(context.Background())
	return &Node{ts: ts, lc: lc, life: life, end: end, Name: shortName(status, status.Self.DNSName), IP: ip4}, nil
}

// Close takes this device off the network. Its keys stay in Dir, so the next
// Up comes back as the same device.
func (n *Node) Close() error {
	n.end()
	return n.ts.Close()
}

// OnRemoved calls removed once if this device is taken off the network,
// for example by another member. The server tells us within a second. It
// returns at once and stops when the node is closed.
func (n *Node) OnRemoved(removed func()) {
	go func() {
		// The stream only fails once the node is closed, so stop quietly then.
		watcher, err := n.lc.WatchIPNBus(n.life, ipn.NotifyInitialState)
		if err != nil {
			return
		}
		defer watcher.Close()
		for {
			msg, err := watcher.Next()
			if err != nil {
				return
			}
			// A removed device's keys stop working, so it is asked to log in again.
			if msg.State != nil && *msg.State == ipn.NeedsLogin {
				removed()
				return
			}
		}
	}()
}

// shortName turns "mac-1.aither.internal." into "mac-1", using the
// network suffix the server reports.
func shortName(status *ipnstate.Status, dnsName string) string {
	return strings.TrimSuffix(dnsName, "."+status.CurrentTailnet.MagicDNSSuffix+".")
}
