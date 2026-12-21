package network

import (
	"net/http"

	"github.com/coder/websocket"
)

// linkPath is the only path another xenon app of this device may call: its
// link, over which they agree their host.
const linkPath = "/link"

// Routes adds to routes what the other devices call on this one for the
// network: GET /link opens the link a device keeps to this one.
func (n *Node) Routes(routes *http.ServeMux) {
	routes.HandleFunc("GET "+linkPath, n.serveLink)
}

func (n *Node) serveLink(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	n.useLink(Caller(r), conn)
}
