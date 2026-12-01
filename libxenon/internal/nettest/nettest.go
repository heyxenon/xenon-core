// Package nettest runs a network inside a test, so no real server or person
// is needed.
package nettest

import (
	"net/http/httptest"
	"testing"

	"tailscale.com/net/netns"
	"tailscale.com/tailcfg"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

// Control runs a control server and a relay, set up the way tsnet's own tests
// do. Every device that signs in belongs to the same person, and every joined
// device is reported online, as a real server does for a connected device.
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

// People is Control where every device that signs in is a person, and so a
// network, of its own.
func People(t *testing.T) *testcontrol.Server {
	control := Control(t)
	control.AllNodesSameUser = false
	return control
}
