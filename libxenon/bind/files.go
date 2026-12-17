package bind

import (
	"context"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/permissions"
)

// grantedWait is how long the app gets to say what's allowed, so an app that
// never answers fails the tool in seconds, not at the end of the turn.
const grantedWait = 10 * time.Second

// newAsking asks the app for its accesses with the call "granted"
// {"accesses":["files"]}, answered {"files":false}, shows the card as the
// event "need", and tells the network what's lacking.
func (x *Xenon) newAsking() *permissions.Asking {
	return permissions.New(permissions.App{
		Granted: func(ctx context.Context, accesses []string) (map[string]bool, error) {
			ctx, cancel := context.WithTimeout(ctx, grantedWait)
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
	})
}
