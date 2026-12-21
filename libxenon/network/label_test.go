package network

import "testing"

// A device's label outlives its link, so an offline device keeps its name.
func TestLabelKeptOffline(t *testing.T) {
	n := &Node{table: table{states: map[string]State{}, hosts: map[string]string{}, labels: map[string]string{}, stateArrived: make(chan struct{}, 1), changed: make(chan struct{})}}
	n.hearState("mac-4", []byte(`{"label":"MacBook Pro (4)"}`))
	n.table.mu.Lock()
	n.forgetState("mac-4")
	n.table.mu.Unlock()
	if got := n.Label("mac-4"); got != "MacBook Pro (4)" {
		t.Fatalf("Label = %q", got)
	}
	if got := n.Label("never-seen"); got != "never-seen" {
		t.Fatalf("Label = %q", got)
	}
}
