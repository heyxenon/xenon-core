package main

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"slices"
)

// allowed is the one server the relay connects to: Headscale, which is the
// DERP server too. A device dials it by name, or by an address its name has.
type allowed struct {
	host, port string
	lookup     func(ctx context.Context, host string) ([]string, error)
}

func newAllowed(control string, lookup func(ctx context.Context, host string) ([]string, error)) (*allowed, error) {
	u, err := url.Parse(control)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("%q isn't the URL of a server", control)
	}
	port := u.Port()
	if port == "" && u.Scheme == "http" {
		port = "80"
	} else if port == "" {
		port = "443"
	}
	return &allowed{host: u.Hostname(), port: port, lookup: lookup}, nil
}

// check reports whether the relay may connect to target, a host and port.
func (a *allowed) check(ctx context.Context, target string) bool {
	host, port, err := net.SplitHostPort(target)
	if err != nil || port != a.port {
		return false
	}
	if host == a.host {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	addresses, err := a.lookup(ctx, a.host)
	return err == nil && slices.ContainsFunc(addresses, func(address string) bool { return ip.Equal(net.ParseIP(address)) })
}
