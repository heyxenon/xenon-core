package control

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// The paths the other devices call on this one for control, each followed by
// a target, e.g. /press/iphone.
const (
	pressPath  = "/press/"
	unlinkPath = "/unlink/"
	ringPath   = "/ring/"
	bellPath   = "/bell/"
	stopPath   = "/stop"
)

// Routes adds to routes what the other devices call on this one for control.
func (b *Buddy) Routes(routes *http.ServeMux) {
	routes.HandleFunc("GET "+pressPath+"{target}", b.serve)
	routes.HandleFunc("POST "+unlinkPath+"{target}", b.serveUnlink)
	routes.HandleFunc("POST "+ringPath+"{target}", b.serveRing)
	routes.HandleFunc("GET "+bellPath+"{target}", b.serveBell)
	routes.HandleFunc("POST "+stopPath, b.serveStop)
}

// serveStop is the peers' POST /stop: the device this keyboard is linked to
// asks it to stop pressing there, as its person pressed Stop.
func (b *Buddy) serveStop(w http.ResponseWriter, r *http.Request) {
	if network.Caller(r) != b.node.StateOf(b.node.Name).LinkedTo {
		http.Error(w, (&words.Word{Key: "control.not_pressing_you", Args: words.Args{"device": b.node.Name}}).Error(), http.StatusForbidden)
		return
	}
	b.stopServed()
}

// serveUnlink is the peers' POST /unlink/{target}: another keyboard links
// to target, so this one lets go of it, unless someone presses through it.
// A keyboard busy pressing or linking holds b.mu, so it answers at once
// rather than wait on another keyboard asking the same of it.
func (b *Buddy) serveUnlink(w http.ResponseWriter, r *http.Request) {
	if b.node.StateOf(b.node.Name).ControlledBy != "" || !b.mu.TryLock() {
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	defer b.mu.Unlock()
	if target := r.PathValue("target"); b.node.StateOf(b.node.Name).LinkedTo == target {
		_ = b.finish(target)
	}
}

// serveRing is the peers' POST /ring/{target}: a device asks this one to ring
// the doorbell it serves for target.
func (b *Buddy) serveRing(w http.ResponseWriter, r *http.Request) {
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
	defer func() { _ = conn.CloseNow() }()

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
