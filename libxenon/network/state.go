package network

import (
	"encoding/json"
	"reflect"
	"sync"
)

// table is the state of every device this one knows, its own too.
type table struct {
	mu     sync.Mutex
	states map[string]State // by device name

	// stateArrived is rung when a device tells us its state, its link
	// closes, or this device's own state changes. It holds one ring.
	stateArrived chan struct{}
}

// StateOf is the state this device knows of a device, e.g. its own.
func (n *Node) StateOf(device string) State {
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	return n.table.states[device]
}

// Label is what people call device: the label it gave itself, or its
// network name until it tells one.
func (n *Node) Label(device string) string {
	if label := n.StateOf(device).Label; label != "" {
		return label
	}
	return device
}

// SetState changes this device's state and tells each linked device, e.g.
// SetState(func(s *State) { s.Label = "My Mac" }).
func (n *Node) SetState(change func(*State)) {
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	state := n.table.states[n.Name]
	before := state
	change(&state)
	n.table.states[n.Name] = state
	if reflect.DeepEqual(state, before) { // nothing changed: nobody to tell
		return
	}
	n.table.ring() // OnPeers hears this device's own change too
	// Under the lock, so every device hears the changes in order.
	n.SendAll("state", state)
}

// hearState keeps the state a linked device told us.
func (n *Node) hearState(from string, body json.RawMessage) {
	var state State
	if json.Unmarshal(body, &state) != nil {
		return
	}
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	n.table.states[from] = state
	n.table.ring()
}

// forgetState forgets the state of a device whose link closed; it tells
// its state again when a new link opens.
func (n *Node) forgetState(device string) {
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	delete(n.table.states, device)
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
