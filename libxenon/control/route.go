package control

import (
	"slices"

	"github.com/heyxenon/xenon-core/libxenon/network"
)

// route says how to press on target, from devices (this one, me, included):
// the tries in order, each a list of devices raced against each other, and
// who controls target now, if anyone. The target goes first when it presses
// on itself, then me when I'm its buddy (a self press, with no socket), then
// its other buddies, the one linked to it first. tries is empty when nothing
// can press on target.
func route(me, target string, devices []network.Peer) (tries [][]string, controlledBy string) {
	var itself, mine bool
	var buddies []string
	for _, d := range devices {
		s := d.State
		switch {
		case !d.Online:
		case d.Name == target && s.ControlledBy != "":
			return nil, s.ControlledBy
		case d.Name == target && s.Presses:
			itself = true
		case s.LinkedTo == target && s.ControlledBy != "":
			return nil, s.ControlledBy
		case s.LinkedTo != target && (!slices.Contains(s.BuddyFor, target) || s.ControlledBy != ""): // not a free buddy
		case d.Name == me:
			mine = true
		case s.LinkedTo == target:
			buddies = append([]string{d.Name}, buddies...)
		default:
			buddies = append(buddies, d.Name)
		}
	}
	if itself {
		tries = append(tries, []string{target})
	}
	if mine {
		tries = append(tries, []string{me})
	}
	if len(buddies) > 0 {
		tries = append(tries, buddies)
	}
	return tries, ""
}

// Doorbells names the online devices that serve a doorbell, among devices,
// this one, me, included, the likeliest near target first: me, as target's
// person may be here, then target's keyboards, bonded with it over
// Bluetooth, then the rest.
func Doorbells(me, target string, devices []network.Peer) []string {
	var near, far []string
	for _, d := range devices {
		switch {
		case !d.Online || !d.State.Doorbell || d.Name == target:
		case d.Name == me:
			near = append([]string{me}, near...)
		case slices.Contains(d.State.BuddyFor, target):
			near = append(near, d.Name)
		default:
			far = append(far, d.Name)
		}
	}
	return append(near, far...)
}
