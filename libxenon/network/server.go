package network

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

// Serve answers calls from this network's devices with h, which holds the
// packages' Routes, and turns away anyone else, and any call for another
// xenon app of this device but its link. It listens inside the
// network, so ports in use on this computer don't matter. It returns once
// listening, and keeps a link open to each online device, over which they
// tell each other their state.
func (n *Node) Serve(h http.Handler) error {
	listener, err := n.ts.Listen("tcp", fmt.Sprintf(":%d", n.peerPort))
	if err != nil {
		return err
	}

	go func() {
		_ = http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The server's rules already keep other networks out; this is in
			// case they are ever wrong.
			who, err := n.lc.WhoIs(r.Context(), r.RemoteAddr)
			if err != nil || who.Node.User != n.network {
				http.Error(w, (&words.Word{Key: "devices.not_this_network"}).Error(), http.StatusForbidden)
				return
			}
			caller := shortName(n.suffix, who.Node.Name)
			o := n.originOf(r, caller)
			if r.URL.Path != linkPath && n.forBeside(caller, o) {
				http.Error(w, (&words.Word{Key: "control.caller_beside"}).Error(), http.StatusForbidden)
				return
			}
			ctx := context.WithValue(r.Context(), callerKey{}, caller)
			ctx = WithOrigin(ctx, o)
			h.ServeHTTP(w, r.WithContext(ctx))
		}))
	}()
	if n.hostPort != 0 {
		n.listenBeside()
		go n.lookBeside()
	}
	go n.keepLinked()
	return nil
}

// URL is where path is on device's peer server, e.g. URL("s26", "/press/iphone").
func (n *Node) URL(device, path string) string {
	return fmt.Sprintf("http://%s:%d%s", device, n.peerPort, path)
}

// CallWait bounds a Call that has no deadline of its own, so a device that
// is away doesn't hold up this one for long.
const CallWait = 30 * time.Second

// Call has device answer method path, sending in as JSON unless it is nil
// and reading the answer into out unless it is nil. A device that answers
// no fails it with a *Refusal.
func (n *Node) Call(ctx context.Context, device, method, path string, in, out any) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, CallWait)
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
	req, err := http.NewRequestWithContext(ctx, method, n.URL(device, path), body)
	if err != nil {
		return err
	}
	resp, err := n.HTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		why, _ := io.ReadAll(resp.Body)
		return &Refusal{Device: device, Why: strings.TrimSpace(string(why))}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// maxBody bounds what a device sends in one call.
const maxBody = 1 << 20

// Decode reads r's JSON body into v, if it isn't over maxBody.
func Decode(w http.ResponseWriter, r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v)
}

// Reply answers a call with v as JSON, or fails it with err: a Word as it
// is, for the caller to say, and anything else as a plain failure, so no
// English or detail of this device goes to another.
func Reply(w http.ResponseWriter, v any, err error) {
	var word *words.Word
	switch {
	case errors.As(err, &word):
		http.Error(w, word.Error(), http.StatusInternalServerError)
	case err != nil:
		http.Error(w, couldntFinish.Error(), http.StatusInternalServerError)
	default:
		_ = json.NewEncoder(w).Encode(v)
	}
}

var couldntFinish = &words.Word{Key: "chat.couldnt_finish"}

// Refusal is a device's answer that it couldn't do what a Call asked.
type Refusal struct {
	Device, Why string
}

// Error is the device's word as it is, for the app to say, or else its
// plain answer with its name.
func (r *Refusal) Error() string {
	if words.Of(r.Why) != nil {
		return r.Why
	}
	return r.Device + ": " + r.Why
}

// ListenPacket opens a free UDP port on this device's address in the
// network, e.g. 100.64.0.7:41234, for screen's WebRTC. That address lives only
// inside tsnet, not on the device's Wi-Fi, so the OS can't open it: only
// devices in the network reach the port, wherever each one is.
func (n *Node) ListenPacket() (net.PacketConn, error) {
	return n.ts.ListenPacket("udp4", netip.AddrPortFrom(n.IP, 0).String())
}

// Caller is the name of the device that made r.
func Caller(r *http.Request) string {
	name, _ := r.Context().Value(callerKey{}).(string)
	return name
}

type callerKey struct{}

// HTTPClient calls devices of this network by name, e.g. http://pixel:8790/.
// It finds a device's address in this node's own list of peers: tsnet would
// ask MagicDNS, which just after joining can still miss a name and fall back
// to the system's DNS.
func (n *Node) HTTPClient() *http.Client {
	client := *n.client // a copy, so a caller's Timeout stays its own
	return &client
}

// dial connects to a device of this network, named or by its address.
func (n *Node) dial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ip, err := n.addressOf(ctx, host)
	if err != nil {
		return nil, err
	}
	return n.ts.Dial(ctx, network, net.JoinHostPort(ip.String(), port))
}

// addressOf finds the address of a named device, this one or a peer, or of
// a service such as the join service. An address passes through.
func (n *Node) addressOf(ctx context.Context, host string) (netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip, nil
	}
	if host == n.Name {
		return n.IP, nil
	}
	status, err := n.lc.Status(ctx)
	if err != nil {
		return netip.Addr{}, err
	}
	for _, p := range status.Peer {
		if shortName(n.suffix, p.DNSName) == host && len(p.TailscaleIPs) > 0 {
			return p.TailscaleIPs[0], nil
		}
	}
	return netip.Addr{}, fmt.Errorf("no device named %q", host)
}
