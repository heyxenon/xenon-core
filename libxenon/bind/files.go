package bind

import (
	"context"
	"time"
)

// allowWait is how long the app's gate gets to answer, so an app that never
// answers fails the tool in seconds, not at the end of the turn.
const allowWait = 10 * time.Second

// allow asks the app's gate for an access, e.g. "files". It goes to the app
// as the tool "allow", which answers with an error until the person allows it.
func (x *Xenon) allow(ctx context.Context, access string) error {
	ctx, cancel := context.WithTimeout(ctx, allowWait)
	defer cancel()
	_, err := x.runOnApp(ctx, "allow", map[string]any{"access": access})
	return err
}
