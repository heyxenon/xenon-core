package network

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/heyxenon/xenon/libxenon/internal/nettest"
)

// memorySecrets keeps secrets in memory, as an app's secure store does.
type memorySecrets struct {
	mu   sync.Mutex
	kept map[string]string
}

func (m *memorySecrets) Secret(name string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.kept[name], nil
}

func (m *memorySecrets) SetSecret(name, secret string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.kept[name] = secret
	return nil
}

// A device that kept its keys in files moves them into its secrets, comes
// back as the same device after a reinstall empties its folder, and forgets
// them when it leaves.
func TestKeysOutliveAReinstall(t *testing.T) {
	control := nettest.Control(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	first, c := ask(t, control, "phone")
	id := stableID(t, first)
	first.Close()

	c.Secrets = &memorySecrets{kept: map[string]string{}}
	moved, err := Up(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(c.Dir, stateFile)); err == nil {
		t.Error("the state file is still in the folder")
	}
	moved.Close()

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
