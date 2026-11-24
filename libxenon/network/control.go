package network

import (
	"context"
	"slices"
)

// Route says where to send input to press on target, and who controls it
// now, if anyone. to is the target itself first when it presses on itself,
// then the buddies paired with it, the one linked to it first, this device
// too if it is one. to is empty when nothing can press on target.
func (n *Node) Route(ctx context.Context, target string) (to []string, controlledBy string, err error) {
	peers, err := n.Peers(ctx)
	if err != nil {
		return nil, "", err
	}
	devices := append(peers, Peer{Name: n.Name, Online: true, State: n.StateOf(n.Name)})
	itself := false
	for _, d := range devices {
		s := d.State
		switch {
		case !d.Online:
		case d.Name == target && s.ControlledBy != "":
			return nil, s.ControlledBy, nil
		case d.Name == target && s.Presses:
			itself = true // self press: the target presses on itself
		case s.LinkedTo == target && s.ControlledBy != "":
			return nil, s.ControlledBy, nil
		case s.LinkedTo == target:
			to = append([]string{d.Name}, to...)
		case slices.Contains(s.BuddyFor, target) && s.ControlledBy == "":
			to = append(to, d.Name)
		}
	}
	if itself { // self press first, before its buddies
		to = append([]string{target}, to...)
	}
	return to, "", nil
}
