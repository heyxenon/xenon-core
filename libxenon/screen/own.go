package screen

import (
	"context"
	"time"
)

// This device watches its own screen for its model's tools, as an iPhone's
// model looks at the screen its Bluetooth keyboard presses on. The frames
// come straight from the app's encoder, with no connection.

// watchOwn has the app capture this device's screen until unwatchOwn, and
// returns once its first frame came.
func (s *Screen) watchOwn(ctx context.Context) error {
	s.mu.Lock()
	w := s.own
	if w == nil {
		w = &watch{shown: make(chan struct{}), ended: make(chan struct{}), keyCame: make(chan struct{})}
		w.askKey = func() error {
			s.told("keyframe", nil)
			return nil
		}
		s.own = w
		if s.idle != nil {
			s.idle.Stop()
		}
		s.tellEncoding()
	}
	s.mu.Unlock()
	select {
	case <-w.shown:
		return nil
	case <-w.ended:
		return errNotShown
	case <-ctx.Done():
		return ctx.Err()
	}
}

// unwatchOwn stops watching this device's own screen; the capture stops
// after idleShare unless another device watches it.
func (s *Screen) unwatchOwn() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.own == nil {
		return
	}
	s.own.finish(nil)
	s.own = nil
	s.tellEncoding()
	if !s.watched() {
		s.idle = time.AfterFunc(idleShare, s.stopIdleEncoding)
	}
}
