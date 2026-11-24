package control

import (
	"context"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/heyxenon/xenon/libxenon/network"
)

// Routes is what the other devices call on this one for control.
func (b *Buddy) Routes() http.Handler {
	routes := http.NewServeMux()
	routes.HandleFunc("GET /press/{target}", b.serve)
	return routes
}

// serve is the peers' GET /press/{target}: a controller presses on target,
// this device itself or one it is the buddy of, one Input per message, until
// it closes the socket or stops answering.
func (b *Buddy) serve(w http.ResponseWriter, r *http.Request) {
	target, controller := r.PathValue("target"), network.Caller(r)
	if !b.take(controller) {
		http.Error(w, "Another device is pressing here now.", http.StatusConflict)
		return
	}
	defer b.letGo(target)
	press := b.self
	if target != b.node.Name {
		press = func(in Input) error { return b.Press(target, in) }
	}
	// Linked, or the presser checked, before answering, so a buddy that can't
	// reach target or a device whose presser is off loses the race.
	if err := press(Input{}); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()

	// Reading and pressing are apart, so a long paste being typed doesn't
	// stop the reads that answer the controller's pings.
	inputs := make(chan Input, 64)
	pressed := make(chan struct{})
	go func() {
		defer close(pressed)
		for in := range inputs {
			if err := press(in); err != nil {
				conn.Close(websocket.StatusInternalError, err.Error())
				return
			}
		}
	}()
	defer func() { close(inputs); <-pressed }()

	go keepAlive(r.Context(), conn)
	for {
		var in Input
		if wsjson.Read(r.Context(), conn, &in) != nil {
			return
		}
		select {
		case inputs <- in:
		default: // 64 behind: better to stop than to press late
			return
		}
	}
}

// take makes controller the one pressing here, if nobody is.
func (b *Buddy) take(controller string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.node.StateOf(b.node.Name).ControlledBy != "" {
		return false
	}
	b.node.SetState(func(s *network.State) { s.ControlledBy = controller })
	return true
}

// letGo lets go of everything on target and frees this device for the next
// controller.
func (b *Buddy) letGo(target string) {
	if target == b.node.Name {
		b.self(Input{Release: true})
	} else {
		b.Press(target, Input{Release: true})
	}
	b.node.SetState(func(s *network.State) { s.ControlledBy = "" })
}

// keepAlive pings c every 5 s and closes it when an answer takes over 10 s,
// until ctx ends. tsnet alone notices a device that dropped off only after
// about two hours, and a buddy would hold its keys down that long.
func keepAlive(ctx context.Context, c *websocket.Conn) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
		pinging, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := c.Ping(pinging)
		cancel()
		if err != nil {
			c.CloseNow()
			return
		}
	}
}
