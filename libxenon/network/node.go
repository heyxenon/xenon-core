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

// Up brings back a device that has joined before: its keys are in c.Dir.
// A device that never joined uses Ask instead.
func Up(ctx context.Context, c Config) (*Node, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.JoinSeconds)*time.Second)
	defer cancel()
	return join(ctx, c, nil)
}

// Ask joins without a key: the person signs in, and the device joins their
// network. shown gets the sign-in link to show them, e.g. as a QR code, and
// gets a new one whenever the old one stops working. Ask returns once they
// sign in, or when ctx ends. It needs an empty c.Dir.
func Ask(ctx context.Context, c Config, shown func(link string)) (*Node, error) {
	return join(ctx, c, shown)
}

func join(ctx context.Context, c Config, shown func(string)) (*Node, error) {
	envknob.SetNoLogsNoSupport() // don't upload logs to Tailscale Inc

	ts := &tsnet.Server{
		ControlURL: c.ControlURL,
		Hostname:   c.Hostname,
		Dir:        c.Dir,
	}
	if shown != nil {
		stop, err := passLinks(ctx, ts, shown)
		if err != nil {
			ts.Close()
			return nil, err
		}
		defer stop()
	}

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

// passLinks hands shown each sign-in link the server sends, e.g.
// https://<server>/register/hskey-authreq-..., until stop is called. Links
// come on tsnet's message bus, the one ts.Up itself waits on; the first
// message repeats a link sent before we started listening. A restarted
// server forgets its links, and tsnet then gets a new one.
func passLinks(ctx context.Context, ts *tsnet.Server, shown func(string)) (stop func(), err error) {
	lc, err := ts.LocalClient() // starts ts
	if err != nil {
		return nil, err
	}
	watcher, err := lc.WatchIPNBus(ctx, ipn.NotifyInitialState)
	if err != nil {
		return nil, err
	}
	go func() {
		for {
			msg, err := watcher.Next()
			if err != nil {
				return // stopped
			}
			if msg.BrowseToURL != nil {
				shown(*msg.BrowseToURL)
			}
		}
	}()
	return func() { watcher.Close() }, nil
}

// Close takes the device off the network; its keys stay in Dir.
func (n *Node) Close() error {
	n.end()
	return n.ts.Close()
}

// Leave takes this device off the network for good: it signs out, so the
// server stops accepting its keys, then forgets them.
func (n *Node) Leave(ctx context.Context, c Config) error {
	if err := n.lc.Logout(ctx); err != nil {
		return err
	}
	return n.Forget(c)
}

// Forget closes the node and deletes its keys, so the device next joins as a
// new one. Leave calls it; call it yourself once OnRemoved fires.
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
