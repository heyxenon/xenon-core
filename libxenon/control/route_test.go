package control

import (
	"slices"
	"testing"

	"github.com/heyxenon/xenon/libxenon/network"
)

func TestRoute(t *testing.T) {
	on := func(name string, s network.State) network.Peer {
		return network.Peer{Name: name, Online: true, State: s}
	}
	for _, c := range []struct {
		name, target string
		devices      []network.Peer
		to           []string
		by           string
	}{
		{"itself first, then its buddies, the linked one first", "phone", []network.Peer{
			on("phone", network.State{Presses: true}),
			on("mac", network.State{BuddyFor: []string{"phone"}}),
			on("s26", network.State{BuddyFor: []string{"phone"}, LinkedTo: "phone"}),
		}, []string{"phone", "s26", "mac"}, ""},
		{"busy itself", "phone", []network.Peer{
			on("phone", network.State{Presses: true, ControlledBy: "mac"}),
		}, nil, "mac"},
		{"busy through its linked buddy", "iphone", []network.Peer{
			on("s26", network.State{BuddyFor: []string{"iphone"}, LinkedTo: "iphone", ControlledBy: "mac"}),
		}, nil, "mac"},
		{"a busy buddy that isn't linked is skipped", "iphone", []network.Peer{
			on("s26", network.State{BuddyFor: []string{"iphone"}, ControlledBy: "mac"}),
			on("pixel", network.State{BuddyFor: []string{"iphone"}}),
		}, []string{"pixel"}, ""},
		{"an offline buddy doesn't count", "iphone", []network.Peer{
			{Name: "s26", State: network.State{BuddyFor: []string{"iphone"}}},
		}, nil, ""},
	} {
		if to, by := route(c.target, c.devices); !slices.Equal(to, c.to) || by != c.by {
			t.Errorf("%s: got %v by %q, want %v by %q", c.name, to, by, c.to, c.by)
		}
	}
}
