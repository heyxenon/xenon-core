// Package network puts this device on the xenon network: a Tailscale node
// inside the app (tsnet), joined to xenon's own control server (Headscale).
package network

import (
	"context"
	"net/netip"
	"os"
	"strings"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/envknob"
	"tailscale.com/ipn"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
)

// Node is this device on the network.
type Node struct {
	Name string // e.g. "mac"
	IP   netip.Addr

	ts       *tsnet.Server
	lc       *local.Client
	life     context.Context // ends on Close, which stops the listeners
	end      context.CancelFunc
	network  tailcfg.UserID // the server keeps each network as one user
	suffix   string         // e.g. "aither.internal"
	peerPort uint16
	hello    Hello
}

// Up joins the network. authKey is only used the first time; after that the
// device is remembered in c.Dir and a new key is ignored, so joining with a
// new key needs an empty c.Dir.
func Up(ctx context.Context, c Config, authKey string) (*Node, error) {
	envknob.SetNoLogsNoSupport() // don't upload logs to Tailscale Inc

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
	lc, err := ts.LocalClient()
	if err != nil {
		ts.Close()
		return nil, err
	}

	ip4, _ := ts.TailscaleIPs()
	life, end := context.WithCancel(context.Background())
	suffix := status.CurrentTailnet.MagicDNSSuffix
	return &Node{
		Name:     shortName(suffix, status.Self.DNSName), // the server may have renamed us
		IP:       ip4,
		ts:       ts,
		lc:       lc,
		life:     life,
		end:      end,
		network:  status.Self.UserID,
		suffix:   suffix,
		peerPort: c.PeerPort,
		hello:    c.Hello,
	}, nil
}

// Close takes the device off the network; its keys stay in Dir.
func (n *Node) Close() error {
	n.end()
	return n.ts.Close()
}

// Leave takes this device off the network for good: the join service drops
// it, then the device forgets it.
func (n *Node) Leave(ctx context.Context, c Config, joined Joined) error {
	if err := Remove(ctx, c, joined.Token, joined.Name); err != nil {
		return err
	}
	return n.Forget(c)
}

// Forget closes the node and deletes its keys, so a later join starts fresh
// with a new key. Call it after Leave's server step, or once OnRemoved fires.
func (n *Node) Forget(c Config) error {
	n.Close()
	return os.RemoveAll(c.Dir)
}

// OnRemoved calls removed if this device is taken off the network. It
// returns at once.
func (n *Node) OnRemoved(removed func()) {
	go func() {
		watcher, err := n.lc.WatchIPNBus(n.life, ipn.NotifyInitialState)
		if err != nil {
			return
		}
		defer watcher.Close()
		for {
			msg, err := watcher.Next()
			if err != nil {
				return // the node was closed
			}
			// A removed device's keys stop working, so it is asked to log in.
			if msg.State != nil && *msg.State == ipn.NeedsLogin {
				removed()
				return
			}
		}
	}()
}

// shortName turns "mac-1.aither.internal." into "mac-1".
func shortName(suffix, dnsName string) string {
	return strings.TrimSuffix(dnsName, "."+suffix+".")
}
