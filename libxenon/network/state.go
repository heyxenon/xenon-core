package network

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"sync"
)

// table is the state of every device this one knows, its own too.
type table struct {
	mu     sync.Mutex
	states map[string]State // by device name

	// stateArrived is rung when a peer tells us its state, or this device's
	// own changes. It holds one ring.
	stateArrived chan struct{}
}

// StateOf is the state this device knows of a device, e.g. its own.
func (n *Node) StateOf(device string) State {
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	return n.table.states[device]
}

// SetState changes this device's state and tells each device online, e.g.
// SetState(func(s *State) { s.Label = "My Mac" }).
func (n *Node) SetState(change func(*State)) {
	n.table.mu.Lock()
	state := n.table.states[n.Name]
	before := state
	change(&state)
	n.table.states[n.Name] = state
	n.table.mu.Unlock()
	if reflect.DeepEqual(state, before) { // nothing changed: nobody to tell
		return
	}
	n.table.ring() // OnPeers hears this device's own change too
	go n.tellAll(n.life)
}

// meet gets the state of each device online and tells it ours.
func (n *Node) meet(ctx context.Context) {
	peers, err := n.Peers(ctx)
	if err != nil {
		return
	}
	for _, p := range peers {
		if p.Online {
			go func() {
				n.fetchState(ctx, p.Name)
				n.tellState(ctx, p.Name)
			}()
		}
	}
}

// tellAll tells each device online our state.
func (n *Node) tellAll(ctx context.Context) {
	peers, err := n.Peers(ctx)
	if err != nil {
		return
	}
	for _, p := range peers {
		if p.Online {
			go n.tellState(ctx, p.Name)
		}
	}
}

func (n *Node) fetchState(ctx context.Context, device string) error {
	req, _ := http.NewRequestWithContext(ctx, "GET", n.stateURL(device), nil)
	resp, err := n.ts.HTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var state State
	if err := json.NewDecoder(resp.Body).Decode(&state); err != nil {
		return err
	}
	n.setStateOf(device, state)
	return nil
}

func (n *Node) tellState(ctx context.Context, device string) error {
	body, _ := json.Marshal(n.StateOf(n.Name))
	req, _ := http.NewRequestWithContext(ctx, "PUT", n.stateURL(device), bytes.NewReader(body))
	resp, err := n.ts.HTTPClient().Do(req)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// setStateOf sets the whole state of a device, as it told it.
func (n *Node) setStateOf(device string, state State) {
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	n.table.states[device] = state
	n.table.ring()
}

// ring rings stateArrived, unless it rang and wasn't heard yet: one wake-up
// reads every change since.
func (t *table) ring() {
	select {
	case t.stateArrived <- struct{}{}:
	default:
	}
}

// dropGone forgets the state of each device that was online before and
// isn't now: it went offline or left. One that comes online tells us its
// state itself.
func (n *Node) dropGone(before, now []Peer) {
	online := map[string]bool{}
	for _, p := range now {
		online[p.Name] = p.Online
	}
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	for _, p := range before {
		if p.Online && !online[p.Name] {
			delete(n.table.states, p.Name)
		}
	}
}

func (n *Node) stateURL(device string) string {
	return fmt.Sprintf("http://%s:%d/state", device, n.peerPort)
}
