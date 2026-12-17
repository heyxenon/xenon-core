// Package networktest runs a network inside a test: a control server and the
// devices that sign in to it, so tests need no real server or person.
package networktest

import (
	"context"
	"testing"
	"time"

	"tailscale.com/tstest/integration/testcontrol"

	"github.com/heyxenon/xenon-core/libxenon/internal/nettest"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// Control is a control server with every device in one person's network.
// It lives in nettest so that package network's own tests, which can't
// import this package, use it too.
func Control(t *testing.T) *testcontrol.Server {
	return nettest.Control(t)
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
