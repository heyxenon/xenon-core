package control

import (
	"slices"

	"github.com/heyxenon/xenon/libxenon/network"
)

// route says where to send input to press on target, from devices (this one
// included), and who controls it now, if anyone. to is the target itself
// first when it presses on itself, then the buddies paired with it, the one
// linked to it first. to is empty when nothing can press on target.
func route(target string, devices []network.Peer) (to []string, controlledBy string) {
	itself := false
	for _, d := range devices {
		s := d.State
		switch {
		case !d.Online:
		case d.Name == target && s.ControlledBy != "":
			return nil, s.ControlledBy
		case d.Name == target && s.Presses:
			itself = true // self press: the target presses on itself
		case s.LinkedTo == target && s.ControlledBy != "":
			return nil, s.ControlledBy
		case s.LinkedTo == target:
			to = append([]string{d.Name}, to...)
		case slices.Contains(s.BuddyFor, target) && s.ControlledBy == "":
			to = append(to, d.Name)
		}
	}
	if itself { // self press first, before its buddies
		to = append([]string{target}, to...)
	}
	return to, ""
}
