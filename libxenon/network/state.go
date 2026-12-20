package network

import (
	"cmp"
	"encoding/json"
	"reflect"
	"sync"
)

// table is the state of every device this one knows, its own too.
type table struct {
	mu     sync.Mutex
	states map[string]State  // by device name
	hosts  map[string]string // each device's last host, kept once its link closes
	labels map[string]string // each device's last label, kept once its link closes
	beside map[string]bool   // the other xenon apps of this device, found on its loopback

	// stateArrived is rung when a device tells us its state, its link
	// closes, or this device's own state changes. It holds one ring.
	stateArrived chan struct{}
	// changed is closed, and replaced, at each of those changes, for anyone
	// waiting on one.
	changed chan struct{}
}

// StateOf is the state this device knows of a device, e.g. its own.
func (n *Node) StateOf(device string) State {
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	return n.table.states[device]
}

// Changed is closed at the next change of a device's state, a link opening
// or closing included, so a caller can wait for one without polling.
func (n *Node) Changed() <-chan struct{} {
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	return n.table.changed
}

// Label is what people call device: the label it gave itself, kept once
// its link closes, or its network name until it tells one.
func (n *Node) Label(device string) string {
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	return cmp.Or(n.table.states[device].Label, n.table.labels[device], device)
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
	n.table.hosts[n.Name] = state.Host
	if reflect.DeepEqual(state, before) { // nothing changed: nobody to tell
		return
	}
	n.table.ring() // OnPeers hears this device's own change too
	// Under the lock, so every device hears the changes in order.
	_ = n.SendAll("state", state)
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
	if state.Host != "" {
		n.table.hosts[from] = state.Host
	}
	if state.Label != "" {
		n.table.labels[from] = state.Label
	}
	n.table.ring()
}

// forgetState forgets the state of a device whose link closed; it tells
// its state again when a new link opens. The caller holds n.table.mu.
func (n *Node) forgetState(device string) {
	delete(n.table.states, device)
	n.table.ring()
}

// ring tells Changed's waiters, and rings stateArrived unless it rang and
// wasn't heard yet: one wake-up reads every change since. The caller holds
// t.mu.
func (t *table) ring() {
	close(t.changed)
	t.changed = make(chan struct{})
	select {
	case t.stateArrived <- struct{}{}:
	default:
	}
}
