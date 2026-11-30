package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/network"
)

// The paths the other devices call on this one for control, each followed by
// a target, e.g. /press/iphone.
const (
	pressPath  = "/press/"
	pairPath   = "/pair/"
	forgetPath = "/forget/"
	ringPath   = "/ring/"
	bellPath   = "/bell/"
)

// Routes adds to routes what the other devices call on this one for control.
func (b *Buddy) Routes(routes *http.ServeMux) {
	routes.HandleFunc("GET "+pressPath+"{target}", b.serve)
	routes.HandleFunc("POST "+pairPath+"{target}", b.pair)
	routes.HandleFunc("POST "+forgetPath+"{target}", b.forget)
	routes.HandleFunc("POST "+ringPath+"{target}", b.ring)
	routes.HandleFunc("GET "+bellPath+"{target}", b.serveBell)
}

// pair is the peers' POST /pair/{target}: a device asks this one to become
// target's buddy, target's Bluetooth name in the body as JSON. It answers
// once the person accepted on both, or why not in plain words.
func (b *Buddy) pair(w http.ResponseWriter, r *http.Request) {
	var name string
	if err := json.NewDecoder(r.Body).Decode(&name); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := b.Pair(r.Context(), r.PathValue("target"), name, ""); err != nil {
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

// ring is the peers' POST /ring/{target}: a device asks this one to ring the
// doorbell it serves for target.
func (b *Buddy) ring(w http.ResponseWriter, r *http.Request) {
	if err := b.Ring(r.Context(), r.PathValue("target"), ""); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	}
}

// serve is the peers' GET /press/{target}: a controller presses on target,
// this device itself or one it is the buddy of, one Input per message, until
// it closes the socket or stops answering.
func (b *Buddy) serve(w http.ResponseWriter, r *http.Request) {
	target, controller := r.PathValue("target"), network.Caller(r)
	if target != b.node.Name && !slices.Contains(b.node.StateOf(b.node.Name).BuddyFor, target) {
		notPaired := &words.Word{Key: "bluetooth.not_paired", Args: words.Args{"device": target}}
		http.Error(w, notPaired.Error(), http.StatusNotFound)
		return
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
	// Stoppable before the controller hears it has control, so a stop that
	// comes at once isn't missed.
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	b.serving(stop)
	defer b.serving(nil)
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
