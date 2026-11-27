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

// shareScreen turns sharing of this screen on for the tool share_screen,
// once the person here allows it; it is on already when they turned it on.
func (x *Xenon) shareScreen(ctx context.Context) error {
	s, err := x.screenNow()
	if err != nil {
		return err
	}
	if x.ownState().Sharing {
		return nil
	}
	if err := x.allow(ctx, "screen"); err != nil {
		return err
	}
	s.Share(true)
	return nil
}

// stopShowing ends every watch of this screen for the tool share_screen.
func (x *Xenon) stopShowing() {
	if s, err := x.screenNow(); err == nil {
		s.StopShowing()
	}
}

// watchScreen shows device's screen here for the tool share_screen: the
// event "watchOpened" has the app open it before the frames come, and with
// takeControl this device then takes control, once the person there allows it.
func (x *Xenon) watchScreen(ctx context.Context, device string, takeControl bool) error {
	s, err := x.screenNow()
	if err != nil {
		return err
	}
	x.send("watchOpened", map[string]any{"device": device, "control": takeControl})
	if err := s.Watch(ctx, device, 0); err != nil {
		return err
	}
	if !takeControl {
		return nil
	}
	return x.controlFor(ctx, device)
}

// controlFor takes control of device for the tool share_screen. When that
// fails, the event "released" with "why" tells the app, which opened the
// watch with control and hears nothing else: the person there said no or
// didn't answer, or nothing can press on it.
func (x *Xenon) controlFor(ctx context.Context, device string) error {
	_, controller, err := x.controlNow()
	if err == nil {
		err = controller.Control(ctx, device)
	}
	if err != nil {
		x.send("released", map[string]string{"target": device, "why": err.Error()})
	}
	return err
}

// unwatchScreen stops showing device's screen here, and lets go of it.
func (x *Xenon) unwatchScreen(device string) {
	if _, controller, err := x.controlNow(); err == nil {
		controller.Release(device)
	}
	if s, err := x.screenNow(); err == nil {
		s.Unwatch(device)
	}
}

// screenNow is this device's screen, once it has joined the network.
func (x *Xenon) screenNow() (*screen.Screen, error) {
	if _, err := x.node(); err != nil {
		return nil, err
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.screen, nil
}
