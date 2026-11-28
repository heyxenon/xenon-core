package network

import (
	"net/http"

	"github.com/coder/websocket"
)

// Routes adds to routes what the other devices call on this one for the
// network: GET /link opens the link a device keeps to this one.
func (n *Node) Routes(routes *http.ServeMux) {
	routes.HandleFunc("GET /link", n.serveLink)
}

func (n *Node) serveLink(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	n.useLink(Caller(r), conn)
}
