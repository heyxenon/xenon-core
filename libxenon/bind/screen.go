package bind

import (
	"context"

	"github.com/heyxenon/xenon/libxenon/screen"
)

// screenCall is the screen call named name, or nil if there's none.
func screenCall(ctx context.Context, name string, s *screen.Screen) func(args string) (string, error) {
	switch name {
	case "stopShowing": // {}, or {"why":"…"} when the app couldn't capture; ends every watch of this screen, and the event "watchers" says who watches now
		return with(func(a struct{ Why string }) error { s.StopShowing(a.Why); return nil })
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

// stopShowing ends every watch of this screen for the tool share_screen.
func (x *Xenon) stopShowing() {
	if s, err := x.screenNow(); err == nil {
		s.StopShowing("")
	}
}

// watchScreen shows device's screen here for the tool share_screen: the
// event "watchOpened" has the app open it before the frames come, it returns
// once the first frame shows, and with takeControl this device then takes
// control. A device watching itself, for its own tools, opens no watch; on an
// iPhone its keyboard then goes Home, so what the tools type lands in other
// apps rather than in xenon's chat.
func (x *Xenon) watchScreen(ctx context.Context, device string, takeControl bool) error {
	s, err := x.screenNow()
	if err != nil {
		return err
	}
	self, err := x.selfName()
	if err != nil {
		return err
	}
	start, err := x.bringUp(ctx, device)
	if err != nil {
		return err
	}
	if device != self {
		x.send("watchOpened", map[string]any{"device": device, "control": takeControl})
	}
	if start != nil {
		starting, stop := context.WithCancel(ctx)
		defer stop() // a broadcast already running, or one its person starts, shows first
		go start(starting)
	}
	if err := s.WatchShown(ctx, device, 0); err != nil {
		return err
	}
	if device == self && start != nil { // an iPhone with a keyboard
		return x.pressForTool(ctx, device, keys("home"))
	}
	if !takeControl {
		return nil
	}
	return x.controlFor(ctx, device)
}

// controlFor takes control of device for the tool share_screen, held as the
// bluetooth tools' presses are. When that
// fails, as when nothing can press on it, the event "released" with "why"
// tells the app, which opened the watch with control and hears nothing else.
func (x *Xenon) controlFor(ctx context.Context, device string) error {
	_, controller, err := x.controlNow()
	if err == nil {
		err = controller.Control(ctx, device)
	}
	if err == nil {
		x.toolHolds.keep(device, true)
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

// screenShows says whether device's screen shows here now, for the tools.
func (x *Xenon) screenShows(device string) bool {
	s, err := x.screenNow()
	return err == nil && s.Shows(device)
}

// screenPicture is device's screen as it shows here now, for the tools.
func (x *Xenon) screenPicture(ctx context.Context, device string) ([]byte, error) {
	s, err := x.screenNow()
	if err != nil {
		return nil, err
	}
	return s.Picture(ctx, device)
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
