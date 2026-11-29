package network

import (
	"testing"

	"tailscale.com/ipn/ipnstate"
	"tailscale.com/types/views"
)

func TestOwns(t *testing.T) {
	n := &Node{network: 1}
	tags := views.SliceOf([]string{"tag:xenon-join"})
	cases := []struct {
		name string
		peer ipnstate.PeerStatus
		want bool
	}{
		{"own device", ipnstate.PeerStatus{UserID: 1}, true},
		{"someone else's device", ipnstate.PeerStatus{UserID: 2}, false},
		{"tagged service", ipnstate.PeerStatus{UserID: 1, Tags: &tags}, false},
	}
	for _, c := range cases {
		if got := n.owns(&c.peer); got != c.want {
			t.Errorf("%s: owns = %v, want %v", c.name, got, c.want)
		}
	}
}
