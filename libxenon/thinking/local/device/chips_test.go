package device

import (
	"slices"
	"testing"
)

// A device whose llama-server lists a chip tries llama-server's own pick,
// then the CPU; one that lists none, or can't be asked, goes to the CPU.
func TestChips(t *testing.T) {
	own, cpu := []string{"-ngl", "all"}, []string{"--device", "none", "--no-mmproj-offload"}
	for _, c := range []struct {
		listed  string
		appRuns bool
		want    [][]string
	}{
		{"Available devices:\n  HTP0: Hexagon (0 MiB, 0 MiB free)\n", false, [][]string{own, cpu}},
		{"Available devices:\n  Vulkan0: AMD Radeon(TM) Graphics (8122 MiB, 7715 MiB free)\n", false, [][]string{own, cpu}},
		{"Available devices:\n  (none)\n", false, [][]string{cpu}},
		{"", false, [][]string{cpu}},
		{"", true, [][]string{own, cpu}},
	} {
		if got := Chips([]byte(c.listed), c.appRuns); !slices.EqualFunc(got, c.want, slices.Equal) {
			t.Errorf("Chips(%q, %v) = %v, want %v", c.listed, c.appRuns, got, c.want)
		}
	}
}
