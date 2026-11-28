package network

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
)

// Serve answers calls from this network's devices with h and turns away
// anyone else. GET /state is answered here with this device's state;
// PUT /state is where a device tells its own.
// It listens inside the network, so ports in use on this computer don't
// matter. It returns once listening, then gets each online device's state
// and tells it ours.
func (n *Node) Serve(h http.Handler) error {
	listener, err := n.ts.Listen("tcp", fmt.Sprintf(":%d", n.peerPort))
	if err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(n.StateOf(n.Name))
	})
	mux.HandleFunc("PUT /state", func(w http.ResponseWriter, r *http.Request) {
		var state State
		if err := json.NewDecoder(r.Body).Decode(&state); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		n.setStateOf(Caller(r), state)
	})
	mux.Handle("/", h)

	go http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The server's rules already keep other networks out; this is in
		// case they are ever wrong.
		who, err := n.lc.WhoIs(r.Context(), r.RemoteAddr)
		if err != nil || who.Node.User != n.network {
			http.Error(w, "Only devices of this network can call here.", http.StatusForbidden)
			return
		}
		ctx := context.WithValue(r.Context(), callerKey{}, shortName(n.suffix, who.Node.Name))
		mux.ServeHTTP(w, r.WithContext(ctx))
	}))
	go n.meet(n.life)
	return nil
}

// URL is where path is on device's peer server, e.g. URL("s26", "/press/iphone").
func (n *Node) URL(device, path string) string {
	return fmt.Sprintf("http://%s:%d%s", device, n.peerPort, path)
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
	client := n.ts.HTTPClient()
	client.Transport.(*http.Transport).DialContext = n.dial
	return client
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
