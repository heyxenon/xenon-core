package bind

import (
	"context"

	"github.com/heyxenon/xenon/libxenon/screen"
)

// screenCall is the screen call named name, or nil if there's none.
func screenCall(ctx context.Context, name string, s *screen.Screen) func(args string) (string, error) {
	switch name {
	case "share": // e.g. {"on":true} while the person lets their devices watch this screen; the events "encode" and "keyframe" ask for frames
		return with(func(a struct{ On bool }) error { s.Share(a.On); return nil })
	case "stopShowing": // {}; ends every watch of this screen, and the event "watchers" says who watches now
		return with(func(struct{}) error { s.StopShowing(); return nil })
	case "watch": // e.g. {"device":"s26","size":2560}, size being the long side of the largest picture this device shows; frames come to Host.Frame, then the event "unwatched"
		return with(func(a struct {
			Device string
			Size   int
		}) error {
			return s.Watch(ctx, a.Device, a.Size)
		})
	case "unwatch": // e.g. {"device":"s26"}
		return with(func(a struct{ Device string }) error { s.Unwatch(a.Device); return nil })
	}
	return nil
}
