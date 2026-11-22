package network

import (
	"encoding/json"
	"maps"
	"sync"
)

// State is what a device tells the others about itself: named entries, each
// set by one feature, e.g. "ai". Each value is JSON.
type State map[string]json.RawMessage

// table is the state of every device this one knows, its own too.
type table struct {
	mu     sync.Mutex
	states map[string]State // by device name
}

// StateOf is the state this device knows of a device, e.g. its own.
func (n *Node) StateOf(device string) State {
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	return n.table.states[device]
}

// SetState sets one entry of this device's state.
func (n *Node) SetState(entry string, v any) error {
	value, err := json.Marshal(v)
	if err != nil {
		return err
	}
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	state := State{} // a new one, as a reader may still hold the old
	maps.Copy(state, n.table.states[n.Name])
	state[entry] = value
	n.table.states[n.Name] = state
	return nil
}
