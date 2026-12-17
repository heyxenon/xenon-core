package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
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

var errNotTLS = errors.New("the stream didn't start with a TLS hello")

// serverName is the server name the TLS hello a stream starts with asks for;
// complete is false while more of the hello is to come.
func serverName(hello []byte) (name string, complete bool, err error) {
	const header, mostRecord = 5, 1 << 14
	if len(hello) < header {
		return "", false, nil
	}
	size := header + int(binary.BigEndian.Uint16(hello[3:header]))
	if hello[0] != 0x16 || size > header+mostRecord { // 0x16 is a handshake record
		return "", false, errNotTLS
	}
	if len(hello) < size {
		return "", false, nil
	}
	_ = tls.Server(helloConn{hello: bytes.NewReader(hello[:size])}, &tls.Config{
		GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
			name = h.ServerName
			return nil, io.EOF // stops the handshake, which only reads the hello
		},
	}).Handshake()
	return name, true, nil
}

// helloConn hands crypto/tls the hello to read; it uses nothing else of it.
type helloConn struct {
	hello    io.Reader
	net.Conn // nil
}

func (c helloConn) Read(b []byte) (int, error) { return c.hello.Read(b) }
func (helloConn) Write([]byte) (int, error)    { return 0, io.EOF }
