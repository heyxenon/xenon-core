package control

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/heyxenon/xenon/libxenon/network"
)

// The paths the other devices call on this one for control, each followed by
// a target, e.g. /press/iphone.
const (
	pressPath  = "/press/"
	pairPath   = "/pair/"
	forgetPath = "/forget/"
)

// Routes adds to routes what the other devices call on this one for control.
func (b *Buddy) Routes(routes *http.ServeMux) {
	routes.HandleFunc("GET "+pressPath+"{target}", b.serve)
	routes.HandleFunc("POST "+pairPath+"{target}", b.pair)
	routes.HandleFunc("POST "+forgetPath+"{target}", b.forget)
}

// pair is the peers' POST /pair/{target}: a device asks this one to become
// target's buddy, target's Bluetooth name in the body. It answers once the
// person accepted on both, or why not in plain words.
func (b *Buddy) pair(w http.ResponseWriter, r *http.Request) {
	name, _ := io.ReadAll(r.Body)
	if err := b.Pair(r.Context(), r.PathValue("target"), string(name), ""); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	}
}

// forget is the peers' POST /forget/{target}: a device asks this one to stop
// being target's buddy.
func (b *Buddy) forget(w http.ResponseWriter, r *http.Request) {
	if err := b.Forget(r.Context(), r.PathValue("target"), ""); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	}
}

// ask has device do path for this one, e.g. "/pair/iphone" with body
// "iPhone", and returns its error in its own words, waiting up to pairWait.
func ask(ctx context.Context, node *network.Node, device, path, body string) error {
	ctx, cancel := context.WithTimeout(ctx, pairWait)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", node.URL(device, path), strings.NewReader(body))
	resp, err := node.HTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		said, _ := io.ReadAll(resp.Body)
		return errors.New(string(bytes.TrimSpace(said)))
	}
	return nil
}

// serve is the peers' GET /press/{target}: a controller presses on target,
// this device itself or one it is the buddy of, one Input per message, until
// it closes the socket or stops answering.
func (b *Buddy) serve(w http.ResponseWriter, r *http.Request) {
	target, controller := r.PathValue("target"), network.Caller(r)
	if target != b.node.Name && !slices.Contains(b.node.StateOf(b.node.Name).BuddyFor, target) {
		http.Error(w, "This device isn't paired with "+target+".", http.StatusNotFound)
		return
	}
	// A Bluetooth pairing was agreed on both devices, so only a device that
	// presses on itself asks its person.
	if target == b.node.Name {
		if err := b.allows(r.Context(), controller); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
	}
	// Opened before answering, so a buddy that can't reach target or a device
	// whose presser is off loses the race.
	press, err := b.open(controller, target)
	if errors.Is(err, errBusy) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer b.letGo(target)
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	b.serving(stop)
	defer b.serving(nil)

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

	go keepAlive(ctx, conn)
	for {
		var in Input
		if wsjson.Read(ctx, conn, &in) != nil {
			return
		}
		select {
		case inputs <- in:
		default: // 64 behind: better to stop than to press late
			return
		}
	}
}

var errBusy = errors.New("Another device is pressing here now.")

// allows asks this device's person whether controller may press on it,
// unless they always allow it, and waits for the answer up to consentWait. It
// fails when the person says no or doesn't answer.
func (b *Buddy) allows(ctx context.Context, controller string) error {
	var always []allowed
	if b.db.Limit(1).Find(&always, "device = ?", controller); len(always) > 0 {
		return nil
	}
	answer := make(chan bool, 1)
	b.consent.Lock()
	b.asks[controller] = answer
	b.consent.Unlock()
	b.told("controlAsked", map[string]string{"device": controller})
	select {
	case allow := <-answer:
		if allow {
			return nil
		}
		return fmt.Errorf("%s didn't allow control.", b.node.Name)
	case <-ctx.Done():
	case <-time.After(consentWait):
	}
	b.unask(controller, answer)
	return fmt.Errorf("%s didn't answer.", b.node.Name)
}

// unask takes down the question about controller, if answer still waits for
// it.
func (b *Buddy) unask(controller string, answer chan bool) {
	b.consent.Lock()
	defer b.consent.Unlock()
	if b.asks[controller] == answer {
		delete(b.asks, controller)
		b.told("controlUnasked", map[string]string{"device": controller})
	}
}

// Allow is the person's answer to whether controller may press on this
// device; always lets it press without asking from then on.
func (b *Buddy) Allow(controller string, allow, always bool) error {
	if allow && always {
		if err := b.db.Save(&allowed{controller}).Error; err != nil {
			return err
		}
	}
	b.consent.Lock()
	answer := b.asks[controller]
	delete(b.asks, controller)
	b.consent.Unlock()
	if answer != nil {
		answer <- allow
	}
	return nil
}

// StopControl ends the control of the device pressing here now, as the
// person on this device asks.
func (b *Buddy) StopControl() {
	b.consent.Lock()
	stop := b.stopServing
	b.consent.Unlock()
	if stop != nil {
		stop()
	}
}

// serving keeps how to end the control served now, or nil once it ended.
func (b *Buddy) serving(stop context.CancelFunc) {
	b.consent.Lock()
	defer b.consent.Unlock()
	b.stopServing = stop
}

// open makes controller the one pressing here and readies pressing on target:
// this device itself, or one it is the Bluetooth keyboard of. An empty Input
// links that keyboard, or checks the presser is on. On failure nothing stays
// claimed.
func (b *Buddy) open(controller, target string) (func(Input) error, error) {
	if !b.take(controller) {
		return nil, errBusy
	}
	press := b.self
	if target != b.node.Name {
		press = func(in Input) error { return b.Press(target, in) }
	}
	if err := press(Input{}); err != nil {
		b.letGo(target)
		return nil, err
	}
	return press, nil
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

// keepAlive pings c every pingEvery and closes it when an answer takes over pingWait,
// until ctx ends. tsnet alone notices a device that dropped off only after
// about two hours, and a buddy would hold its keys down that long.
func keepAlive(ctx context.Context, c *websocket.Conn) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(pingEvery):
		}
		pinging, cancel := context.WithTimeout(ctx, pingWait)
		err := c.Ping(pinging)
		cancel()
		if err != nil {
			c.CloseNow()
			return
		}
	}
}
