package network

import (
	"encoding/json"
	"net/http"
)

// Routes adds to routes what the other devices call on this one for the
// network: GET /state answers with this device's state, and PUT /state is
// where a device tells its own.
func (n *Node) Routes(routes *http.ServeMux) {
	routes.HandleFunc("GET /state", n.serveState)
	routes.HandleFunc("PUT /state", n.hearState)
}

func (n *Node) serveState(w http.ResponseWriter, r *http.Request) {
	json.NewEncoder(w).Encode(n.StateOf(n.Name))
}

func (n *Node) hearState(w http.ResponseWriter, r *http.Request) {
	var state State
	if err := json.NewDecoder(r.Body).Decode(&state); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	n.setStateOf(Caller(r), state)
}
