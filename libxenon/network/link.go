package network

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// How often this device checks for online devices it has no link to yet.
const linkCheck = 2 * time.Second

// links holds the WebSocket to each device this one is linked to, and what
// to do with each kind of message that arrives on them.
type links struct {
	mu       sync.Mutex
	open     map[string]*websocket.Conn // by device name
	dialing  map[string]bool
	handlers map[string]func(from string, body json.RawMessage)
}

// message is one thing a device tells another over their link.
type message struct {
	Kind string          `json:"kind"`
	Body json.RawMessage `json:"body"`
}

// Handle calls handle with each message of kind that arrives, from any
// device. Call it before Serve.
func (n *Node) Handle(kind string, handle func(from string, body json.RawMessage)) {
	n.links.mu.Lock()
	defer n.links.mu.Unlock()
	n.links.handlers[kind] = handle
}

// Send tells device v, as a message of kind, if they are linked.
func (n *Node) Send(device, kind string, v any) error {
	n.links.mu.Lock()
	conn := n.links.open[device]
	n.links.mu.Unlock()
	if conn == nil {
		return nil // it gets everything it needs when the link opens
	}
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(n.life, 10*time.Second)
	defer cancel()
	return wsjson.Write(ctx, conn, message{Kind: kind, Body: body})
}

// SendAll tells every linked device v, as a message of kind.
func (n *Node) SendAll(kind string, v any) {
	n.links.mu.Lock()
	devices := make([]string, 0, len(n.links.open))
	for device := range n.links.open {
		devices = append(devices, device)
	}
	n.links.mu.Unlock()
	for _, device := range devices {
		go n.Send(device, kind, v)
	}
}

// Linked says whether this device has a link to device.
func (n *Node) Linked(device string) bool {
	n.links.mu.Lock()
	defer n.links.mu.Unlock()
	return n.links.open[device] != nil
}

// keepLinked opens a link to each online device that has none, until the
// node closes. Of two devices, the one whose name sorts first opens it.
func (n *Node) keepLinked() {
	ticker := time.NewTicker(linkCheck)
	defer ticker.Stop()
	for {
		status, err := n.lc.Status(n.life)
		if err != nil {
			return // the node was closed
		}
		for _, p := range status.Peer {
			device := shortName(n.suffix, p.DNSName)
			if p.Online && n.Name < device && n.startDialing(device) {
				go n.openLink(device)
			}
		}
		select {
		case <-ticker.C:
		case <-n.life.Done():
			return
		}
	}
}

// startDialing says whether to open a link to device now: it has no link and nobody
// is dialing it yet.
func (n *Node) startDialing(device string) bool {
	n.links.mu.Lock()
	defer n.links.mu.Unlock()
	if n.links.open[device] != nil || n.links.dialing[device] {
		return false
	}
	n.links.dialing[device] = true
	return true
}

func (n *Node) openLink(device string) {
	ctx, cancel := context.WithTimeout(n.life, 10*time.Second)
	conn, _, err := websocket.Dial(ctx, n.URL(device, "/link"), &websocket.DialOptions{HTTPClient: n.HTTPClient()})
	cancel()

	n.links.mu.Lock()
	delete(n.links.dialing, device)
	n.links.mu.Unlock()
	if err == nil {
		n.useLink(device, conn)
	}
}

// useLink keeps conn as the link to device: it tells device this device's
// state, then hands each message that arrives to its handler until the link
// closes. A newer link to the same device replaces this one.
func (n *Node) useLink(device string, conn *websocket.Conn) {
	conn.SetReadLimit(1 << 20)
	n.links.mu.Lock()
	if old := n.links.open[device]; old != nil {
		old.Close(websocket.StatusNormalClosure, "replaced")
	}
	n.links.open[device] = conn
	n.links.mu.Unlock()

	n.Send(device, "state", n.StateOf(n.Name))
	for {
		var m message
		if err := wsjson.Read(n.life, conn, &m); err != nil {
			break
		}
		n.links.mu.Lock()
		handle := n.links.handlers[m.Kind]
		n.links.mu.Unlock()
		if handle != nil {
			handle(device, m.Body)
		}
	}

	conn.CloseNow()
	n.links.mu.Lock()
	replaced := n.links.open[device] != conn
	if !replaced {
		delete(n.links.open, device)
	}
	n.links.mu.Unlock()
	if !replaced {
		n.forgetState(device)
	}
}
