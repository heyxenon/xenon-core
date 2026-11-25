// Package networktest runs a network inside a test: a control server and the
// devices that sign in to it, so tests need no real server or person.
package networktest

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"tailscale.com/net/netns"
	"tailscale.com/tailcfg"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"

	"github.com/heyxenon/xenon/libxenon/network"
)

// Control is a control server with every device in one person's network.
func Control(t *testing.T) *testcontrol.Server {
	netns.SetEnabled(false)
	t.Cleanup(func() { netns.SetEnabled(true) })
	control := &testcontrol.Server{
		DERPMap:          integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1"),
		DNSConfig:        &tailcfg.DNSConfig{Proxied: true},
		MagicDNSDomain:   "xenon.test",
		RequireAuth:      true,
		AllNodesSameUser: true,
		AllOnline:        true,
		Logf:             logger.Discard,
	}
	control.HTTPTestServer = httptest.NewServer(control)
	t.Cleanup(control.HTTPTestServer.Close)
	return control
}

// Join signs a device named hostname in to control's network.
func Join(t *testing.T, control *testcontrol.Server, hostname string) *network.Node {
	c := network.Config{ControlURL: control.HTTPTestServer.URL, JoinSeconds: 60, PeerPort: 8790, Hostname: hostname, Dir: t.TempDir()}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	node, err := network.Ask(ctx, c, func(link string) { control.CompleteAuth(link) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { node.Close() })
	return node
}
