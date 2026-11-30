package control

import (
	"slices"

	"github.com/heyxenon/xenon/libxenon/network"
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

// Doorbell names the online keyboard of target that serves a doorbell, among
// devices, this one included, or "" when none does.
func Doorbell(target string, devices []network.Peer) string {
	for _, d := range devices {
		if d.Online && d.State.Doorbell && slices.Contains(d.State.BuddyFor, target) {
			return d.Name
		}
	}
	return ""
}
