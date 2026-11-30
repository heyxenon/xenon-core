package bind

import (
	"os"
	"path/filepath"
	"testing"
)

// A pairing kept in the network folder moves beside it, so leaving the
// network, which deletes that folder, keeps it.
func TestPairingsOutliveLeaving(t *testing.T) {
	network := filepath.Join(t.TempDir(), "network")
	if err := os.MkdirAll(network, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(network, "control.db"), []byte("iphone"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := pairingsDir(network)
	os.RemoveAll(network)
	if got, err := os.ReadFile(filepath.Join(dir, "control.db")); err != nil || string(got) != "iphone" {
		t.Fatalf("after leaving: %q, %v", got, err)
	}
}
