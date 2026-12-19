//go:build store

package tools

import (
	"slices"
	"testing"
)

// A store build leaves out the tools the stores forbid, and keeps the rest.
func TestStoreCatalogue(t *testing.T) {
	all := Names(Essential, Standard, Extended)
	for _, name := range []string{"run_command", "write_plugin", "remove_plugin", "act_on_notice", "read_notices"} {
		if slices.Contains(all, name) {
			t.Errorf("the store build has %s", name)
		}
	}
	for _, name := range []string{"run_shortcut", "bluetooth_tap", "list_plugins", "screen"} {
		if !slices.Contains(all, name) {
			t.Errorf("the store build lacks %s", name)
		}
	}
}
