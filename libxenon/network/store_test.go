package network

import (
	"context"
	"testing"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/bind/bindtest"
	"github.com/heyxenon/xenon-core/libxenon/internal/nettest"
)

// A device that keeps its keys in its secrets comes back as the same device
// after a reinstall empties its folder, and forgets them when it leaves.
func TestKeysOutliveAReinstall(t *testing.T) {
	control := nettest.Control(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := config(t, "phone")
	c.ControlURL = control.HTTPTestServer.URL
	c.Secrets = &bindtest.Host{}
	first, err := Ask(ctx, c, func(link string) { control.CompleteAuth(link) })
	if err != nil {
		t.Fatal(err)
	}
	id := stableID(t, first)
	first.Close()

	c.Dir = t.TempDir() // reinstalled: the folder is new, the secrets stay
	again, err := Up(ctx, c)
	if err != nil {
		t.Fatalf("after a reinstall: %v", err)
	}
	if got := stableID(t, again); got != id || again.IP != first.IP {
		t.Errorf("after a reinstall it is %s at %s, not %s at %s", got, again.IP, id, first.IP)
	}

	if err := again.Forget(c); err != nil {
		t.Fatal(err)
	}
	if _, err := Up(ctx, c); err != ErrSignIn {
		t.Errorf("after forgetting, Up gave %v, not ErrSignIn", err)
	}
}

// stableID is the server's ID for node, the same for as long as it is the
// same device.
func stableID(t *testing.T, n *Node) string {
	status, err := n.lc.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return string(status.Self.ID)
}
