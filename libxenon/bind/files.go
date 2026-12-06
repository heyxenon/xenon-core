package bind

import (
	"context"
	"time"

	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/permissions"
)

// allowWait is how long the app's gate gets to answer, so an app that never
// answers fails the tool in seconds, not at the end of the turn.
const allowWait = 10 * time.Second

// allow asks the app's gate for an access, e.g. "files", as the call "allow"
// {"access"}. An access it lacks is asked for as a tool's is.
func (x *Xenon) allow(ctx context.Context, access string) error {
	err := x.askGate(ctx, access)
	if needs := permissions.Lacking(err); needs != nil {
		if err := x.asking.Need(ctx, needs); err != nil {
			return err
		}
		err = x.askGate(ctx, access)
	}
	return err
}

func (x *Xenon) askGate(ctx context.Context, access string) error {
	ctx, cancel := context.WithTimeout(ctx, allowWait)
	defer cancel()
	_, err := x.runOnApp(ctx, "allow", map[string]any{"access": access})
	return err
}

// newAsking asks the app for its accesses with the call "granted"
// {"accesses":["your calendar"]}, answered {"your calendar":false}, shows
// the card as the event "need", and tells the network what's lacking.
func (x *Xenon) newAsking() *permissions.Asking {
	return &permissions.Asking{
		Granted: func(ctx context.Context, accesses []string) (map[string]bool, error) {
			ctx, cancel := context.WithTimeout(ctx, allowWait)
			defer cancel()
			said, err := x.runOnApp(ctx, "granted", map[string]any{"accesses": accesses})
			allowed := map[string]bool{}
			for access, on := range said {
				allowed[access], _ = on.(bool)
			}
			return allowed, err
		},
		Show: func(card permissions.Card) { x.send("need", card) },
		Changed: func(lacking []string) {
			x.setState(func(s *network.State) { s.Lacks = lacking })
		},
	}
}
