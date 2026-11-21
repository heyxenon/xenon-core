// Package network puts this device on the xenon network.
//
// It runs a whole Tailscale node inside the app (tsnet), joined to xenon's
// own control server (Headscale) instead of Tailscale's.
package network

import (
	"context"
	"strings"
	"time"

	"tailscale.com/envknob"
	"tailscale.com/tsnet"
)

// Node is this device, joined.
type Node struct {
	Name string // short name on the network, e.g. "mac"
	IP   string // its address on the network, e.g. "100.64.0.3"

	ts *tsnet.Server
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

	// The server may rename us ("test" -> "test-1") if the name is taken, so
	// read the name back, minus the network suffix the server also tells us:
	// "test-1.aither.internal." -> "test-1".
	name := strings.TrimSuffix(status.Self.DNSName, "."+status.CurrentTailnet.MagicDNSSuffix+".")
	ip4, _ := ts.TailscaleIPs()
	return &Node{ts: ts, Name: name, IP: ip4.String()}, nil
}

// Close takes this device off the network. Its keys stay in Dir, so the next
// Up comes back as the same device.
func (n *Node) Close() error {
	return n.ts.Close()
}
