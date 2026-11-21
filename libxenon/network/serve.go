package network

import (
	"context"
	"net/http"
	"net/netip"
)

// Serve answers calls from this network's devices with h and turns away
// anyone else. It listens inside the network, so ports in use on this
// computer don't matter. It returns once listening.
func (n *Node) Serve(h http.Handler) error {
	listener, err := n.ts.Listen("tcp", netip.AddrPortFrom(n.IP, n.peerPort).String())
	if err != nil {
		return err
	}

	go http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The server's rules already keep other networks out; this is in
		// case they are ever wrong.
		who, err := n.lc.WhoIs(r.Context(), r.RemoteAddr)
		if err != nil || who.Node.User != n.network {
			http.Error(w, "Only devices of this network can call here.", http.StatusForbidden)
			return
		}
		ctx := context.WithValue(r.Context(), callerKey{}, shortName(n.suffix, who.Node.Name))
		h.ServeHTTP(w, r.WithContext(ctx))
	}))
	return nil
}

// Caller is the name of the device that made r.
func Caller(r *http.Request) string {
	name, _ := r.Context().Value(callerKey{}).(string)
	return name
}

type callerKey struct{}
