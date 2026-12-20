// Package network puts this device on the xenon network: a Tailscale node
// inside the app (tsnet), joined to xenon's own control server (Headscale).
package network

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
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
	Name    string // e.g. "mac"
	IP      netip.Addr
	Account Account // who signed it in; the network is theirs

	ts       *tsnet.Server
	lc       *local.Client
	client   *http.Client    // shares its connections across calls
	life     context.Context // ends on Close, which stops the listeners
	end      context.CancelFunc
	network  tailcfg.UserID // the server keeps each network as one user
	suffix   string         // e.g. "xenon.internal"
	peerPort uint16
	seed     string // this install's own host ID; see agreeHost
	hostPort uint16 // the first loopback port where the xenon apps of this device meet, or 0
	// besidePort is the loopback port this node tells its address on, or 0 when none was free.
	besidePort uint16
	table      table
	links      links
}

// Account is the person who signed a device in, as their sign-in provider
// (e.g. Google) knows them.
type Account struct {
	Email   string
	Name    string
	Picture string // a link to their picture, or ""
}

// ErrSignIn means this device has no keys yet, or the server no longer
// accepts them: it was removed, or signed out elsewhere. Ask joins it again.
var ErrSignIn = errors.New("this device must sign in again")

// Up brings back a device that has joined before, with the keys it kept.
// If there are none, or the server no longer accepts them, Up returns
// ErrSignIn; when the server only says so just after Up returns, OnRemoved
// fires instead.
func Up(ctx context.Context, c Config) (*Node, error) {
	// Without keys, starting tsnet would begin a sign-in that Ask then
	// begins again with new keys.
	has, err := hasKeys(c)
	if err != nil {
		return nil, err
	}
	if !has {
		return nil, ErrSignIn
	}
	ctx, signIn := context.WithCancelCause(ctx)
	defer signIn(nil)
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.JoinSeconds)*time.Second)
	defer cancel()
	node, err := join(ctx, c, func(msg ipn.Notify) {
		if mustSignIn(msg) {
			signIn(ErrSignIn)
		}
	})
	if errors.Is(context.Cause(ctx), ErrSignIn) {
		return nil, ErrSignIn
	}
	return node, err
}

// Ask joins by signing in: the person signs in, and the device joins their
// network. It works for a new device and for one the server dropped. shown
// gets the sign-in link to show them, e.g. as a QR code, and gets a new one
// whenever the old one stops working; it is called from a background
// goroutine. Ask returns once they sign in, or when ctx ends.
func Ask(ctx context.Context, c Config, shown func(link string)) (*Node, error) {
	return join(ctx, c, func(msg ipn.Notify) {
		if msg.BrowseToURL != nil {
			shown(*msg.BrowseToURL)
		}
	})
}

// join starts the device and waits until it is on the network. heard gets
// each message tsnet sends meanwhile, e.g. a sign-in link or a state change.
func join(ctx context.Context, c Config, heard func(ipn.Notify)) (*Node, error) {
	envknob.SetNoLogsNoSupport() // don't upload logs to Tailscale Inc

	ts := &tsnet.Server{
		ControlURL: c.ControlURL,
		Hostname:   c.Hostname,
		Dir:        c.Dir,
	}
	if c.Secrets != nil {
		store, err := openStore(c)
		if err != nil {
			return nil, err
		}
		ts.Store = store
	}
	stop, err := listen(ctx, ts, heard)
	if err != nil {
		ts.Close()
		return nil, err
	}
	defer stop()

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
	// A request cancelled while dialing would leave its connection idle, and ts.Close then waits 5 s for it.
	lc = &local.Client{Dial: lc.Dial, Transport: &http.Transport{DialContext: lc.Dial, DisableKeepAlives: true}}

	ip4, _ := ts.TailscaleIPs()
	life, end := context.WithCancel(context.Background())
	suffix := status.CurrentTailnet.MagicDNSSuffix
	profile := status.User[status.Self.UserID]
	name := shortName(suffix, status.Self.DNSName) // the server may have renamed us
	seed := hostSeed(c.Secrets, status.Self.UserID)
	state := c.State
	if c.HostPort == 0 {
		state.Host = seed
	}
	node := &Node{
		Name:     name,
		IP:       ip4,
		Account:  Account{Email: profile.LoginName, Name: profile.DisplayName, Picture: profile.ProfilePicURL},
		ts:       ts,
		lc:       lc,
		life:     life,
		end:      end,
		network:  status.Self.UserID,
		suffix:   suffix,
		peerPort: c.PeerPort,
		seed:     seed,
		hostPort: c.HostPort,
		table:    table{states: map[string]State{name: state}, hosts: map[string]string{name: state.Host}, labels: map[string]string{}, beside: map[string]bool{}, stateArrived: make(chan struct{}, 1), changed: make(chan struct{})},
		links:    links{open: map[string]*link{}, dialing: map[string]bool{}, handlers: map[string]func(string, json.RawMessage){}},
	}
	node.client = ts.HTTPClient()
	node.client.Transport.(*http.Transport).DialContext = node.dial
	node.client.Transport = originTransport{RoundTripper: node.client.Transport, node: node}
	node.Handle("state", node.hearState)
	return node, nil
}

// listen starts ts and hands heard each message on tsnet's message bus, the
// one ts.Up itself waits on, until stop is called. The first message repeats
// the state and any sign-in link from before we started listening; a
// restarted server forgets its links, and tsnet then gets a new one.
func listen(ctx context.Context, ts *tsnet.Server, heard func(ipn.Notify)) (stop func(), err error) {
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
			heard(msg)
		}
	}()
	return func() { watcher.Close() }, nil
}

// Close takes the device off the network; its keys stay in Dir.
func (n *Node) Close() error {
	n.end()
	return n.ts.Close()
}

// SignOut signs this device out, so the server stops accepting its keys.
func (n *Node) SignOut(ctx context.Context) error {
	return n.lc.Logout(ctx)
}

// Forget closes the node and deletes its keys, so the device next joins as a
// new one: after SignOut, or once OnRemoved fires.
func (n *Node) Forget(c Config) error {
	n.Close()
	if c.Secrets != nil {
		if err := c.Secrets.SetSecret(stateSecret, ""); err != nil {
			return err
		}
	}
	return os.RemoveAll(c.Dir)
}

// OnRemoved calls removed if the server stops accepting this device: it was
// removed or signed out, here or elsewhere, also when that is only found out just
// after Up. It returns at once; removed is called from a background
// goroutine.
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
			if mustSignIn(msg) {
				removed()
				return
			}
		}
	}()
}

// hasKeys reports whether the device kept keys from joining before.
func hasKeys(c Config) (bool, error) {
	if c.Secrets != nil {
		store, err := openStore(c)
		if err != nil {
			return false, err
		}
		return !store.empty(), nil
	}
	_, err := os.Stat(filepath.Join(c.Dir, "tailscaled.state"))
	return err == nil, nil
}

// mustSignIn tells from a tsnet message that the server no longer accepts
// this device's keys. A device that starts without keys, or loses them while
// running, goes to NeedsLogin; one that starts with keys the server has since
// dropped first reports Running and then gets a sign-in link.
func mustSignIn(msg ipn.Notify) bool {
	return msg.State != nil && *msg.State == ipn.NeedsLogin || msg.BrowseToURL != nil
}

// shortName turns "mac-1.xenon.internal." into "mac-1".
func shortName(suffix, dnsName string) string {
	return strings.TrimSuffix(dnsName, "."+suffix+".")
}
