package bind

import (
	"os"
	"path/filepath"
)

// pairingsDir is where this device remembers whom it is the Bluetooth
// keyboard of: beside the network folder, not in it, as a bond outlives
// leaving the network, which deletes that folder. A record kept in it by an
// older version moves out first.
func pairingsDir(network string) string {
	kept := filepath.Dir(network)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		os.Rename(filepath.Join(network, "control.db"+suffix), filepath.Join(kept, "control.db"+suffix))
	}
	return kept
}
