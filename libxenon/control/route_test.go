package control

import (
	"slices"
	"testing"

	"github.com/heyxenon/xenon-core/libxenon/network"
)

func TestRoute(t *testing.T) {
	on := func(name string, s network.State) network.Peer {
		return network.Peer{Name: name, Online: true, State: s}
	}
	for _, c := range []struct {
		name, target string
		devices      []network.Peer
		tries        [][]string
		by           string
	}{
		{"itself first, then its buddies, the linked one first", "phone", []network.Peer{
			on("phone", network.State{Presses: true}),
			on("mac", network.State{BuddyFor: []string{"phone"}}),
			on("s26", network.State{BuddyFor: []string{"phone"}, LinkedTo: "phone"}),
		}, [][]string{{"phone"}, {"s26", "mac"}}, ""},
		{"me as its buddy before the others", "iphone", []network.Peer{
			on("me", network.State{BuddyFor: []string{"iphone"}}),
			on("s26", network.State{BuddyFor: []string{"iphone"}}),
		}, [][]string{{"me"}, {"s26"}}, ""},
		{"busy itself", "phone", []network.Peer{
			on("phone", network.State{Presses: true, ControlledBy: "mac"}),
		}, nil, "mac"},
		{"busy through its linked buddy", "iphone", []network.Peer{
			on("s26", network.State{BuddyFor: []string{"iphone"}, LinkedTo: "iphone", ControlledBy: "mac"}),
		}, nil, "mac"},
		{"a busy buddy that isn't linked is skipped", "iphone", []network.Peer{
			on("s26", network.State{BuddyFor: []string{"iphone"}, ControlledBy: "mac"}),
			on("pixel", network.State{BuddyFor: []string{"iphone"}}),
		}, [][]string{{"pixel"}}, ""},
		{"an offline buddy doesn't count", "iphone", []network.Peer{
			{Name: "s26", State: network.State{BuddyFor: []string{"iphone"}}},
		}, nil, ""},
	} {
		tries, by := route("me", c.target, c.devices)
		if !slices.EqualFunc(tries, c.tries, slices.Equal) || by != c.by {
			t.Errorf("%s: got %v by %q, want %v by %q", c.name, tries, by, c.tries, c.by)
		}
	}
}

// The doorbells nearest an iPhone ring first: this device, then the
// iPhone's keyboards, then the rest; offline ones and non-doorbells never.
func TestDoorbells(t *testing.T) {
	on := func(name string, s network.State) network.Peer {
		return network.Peer{Name: name, Online: true, State: s}
	}
	devices := []network.Peer{
		on("mac", network.State{Doorbell: true}),
		on("me", network.State{Doorbell: true}),
		on("pc", network.State{}),
		on("s26", network.State{Doorbell: true, BuddyFor: []string{"iphone"}}),
		{Name: "watch", State: network.State{Doorbell: true}},
	}
	if got, want := Doorbells("me", "iphone", devices), []string{"me", "s26", "mac"}; !slices.Equal(got, want) {
		t.Errorf("rings %v, want %v", got, want)
	}
}
