package network

import (
	"context"
	"slices"
)

// Route says where to send input to press on target, and who controls it
// now, if anyone. to is the target itself when it presses on itself;
// otherwise the buddies paired with it, the one linked to it first, this
// device too if it is one. to is empty when nothing can press on target.
func (n *Node) Route(ctx context.Context, target string) (to []string, controlledBy string, err error) {
	peers, err := n.Peers(ctx)
	if err != nil {
		return nil, "", err
	}
	devices := append(peers, Peer{Name: n.Name, Online: true, State: n.StateOf(n.Name)})
	for _, d := range devices {
		s := d.State
		switch {
		case !d.Online:
		case d.Name == target && s.ControlledBy != "":
			return nil, s.ControlledBy, nil
		case d.Name == target && s.Presses:
			return []string{target}, "", nil
		case s.LinkedTo == target && s.ControlledBy != "":
			return nil, s.ControlledBy, nil
		case s.LinkedTo == target:
			to = append([]string{d.Name}, to...)
		case slices.Contains(s.BuddyFor, target) && s.ControlledBy == "":
			to = append(to, d.Name)
		}
	}
	return to, "", nil
}
