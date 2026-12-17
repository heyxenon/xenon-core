package bind

import (
	"testing"

	"github.com/heyxenon/xenon-core/libxenon/network"
)

func TestNetworkCounts(t *testing.T) {
	peers := []network.Peer{{State: network.State{Kind: network.Phone}}, {State: network.State{Kind: network.Tablet}}, {State: network.State{Kind: network.TV}}}
	got := networkCounts("laptop", peers)
	want := map[string]any{"devices": 4, "phones": 2, "computers": 1, "tvs": 1, "watches": 0}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
}
