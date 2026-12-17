package control

import (
	"slices"

	"github.com/heyxenon/xenon-core/libxenon/network"
)

// View is a device's Control view: who presses on it and on whom it presses,
// one row per pairing, from everyone's state.
type View struct {
	Controlling []Row `json:"controlling"` // its buddies
	Controlled  []Row `json:"controlled"`  // devices it is the buddy of
}

// Row is one device in a View.
type Row struct {
	Device string `json:"device"`
	Online bool   `json:"online"`
	Busy   string `json:"busy"` // the device controlling through this pairing now, or ""
}

// ViewOf is me's View, from my own state and my peers'. An offline peer
// tells nothing, so only my own pairings with it still show.
func ViewOf(me string, own network.State, peers []network.Peer) View {
	var v View
	online := map[string]bool{}
	for _, p := range peers {
		online[p.Name] = p.Online
		if s := p.State; slices.Contains(s.BuddyFor, me) {
			v.Controlling = append(v.Controlling, Row{Device: p.Name, Online: p.Online, Busy: busyOn(s, me)})
		}
	}
	for _, target := range own.BuddyFor {
		v.Controlled = append(v.Controlled, Row{Device: target, Online: online[target], Busy: busyOn(own, target)})
	}
	return v
}

// busyOn is the device controlling target through buddy now, or "".
func busyOn(buddy network.State, target string) string {
	if buddy.LinkedTo == target {
		return buddy.ControlledBy
	}
	return ""
}
