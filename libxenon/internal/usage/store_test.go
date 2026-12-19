//go:build store

package usage

import (
	"path/filepath"
	"testing"
)

// A store build sends nothing, even with sharing turned on and a secret.
func TestStoreSendsNothing(t *testing.T) {
	u, sent := opened(filepath.Join(t.TempDir(), "usage.json"), "1")
	u.Share(true)
	u.Count("opened", nil) // sends from a goroutine only when on, so an empty channel now is final
	if u.Sharing() || len(sent) != 0 {
		t.Error("a store build shares counts")
	}
}
