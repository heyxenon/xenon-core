package network

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const (
	// linkCheck is how often this device checks for online devices it has no
	// link to yet.
	linkCheck = 2 * time.Second

	// linkBacklog is how many messages may wait for one link. A device that
	// falls that far behind loses its link, and gets everything again once it
	// opens anew.
	linkBacklog = 256

	// linkWait bounds opening a link, writing one message on it, and its
	// answer to a ping.
	linkWait = 10 * time.Second
)

// linkPing is how often a link is pinged. A device whose app was killed or
// reinstalled leaves its links looking open, and nobody would open new ones.
// A test shortens it.
var linkPing = 5 * time.Second

// links holds the link to each device this one is linked to, and what to
// do with each kind of message that arrives on them.
type links struct {
	mu       sync.Mutex
	open     map[string]*link // by device name
	dialing  map[string]bool
	handlers map[string]func(from string, body json.RawMessage)
	opened   []func(device string) // OnLink's
	closed   []func(device string)
}

// link is the WebSocket to one device, and the messages waiting to go on it.
type link struct {
	conn *websocket.Conn
	out  chan message // closed once the link is no longer in links.open
}

// message is one thing a device tells another over their link.
type message struct {
	Kind string          `json:"kind"`
	Body json.RawMessage `json:"body"`
}

// Handle calls handle with each message of kind that arrives, from any
// device, one at a time in the order each device sent them. Call it before
// Serve.
func (n *Node) Handle(kind string, handle func(from string, body json.RawMessage)) {
	n.links.mu.Lock()
	defer n.links.mu.Unlock()
	n.links.handlers[kind] = handle
}

// OnLink calls opened with each device a link opens to, before any of its
// messages is handled, and closed once that link closes. Each caller of it
// is told. Call it before Serve.
func (n *Node) OnLink(opened, closed func(device string)) {
	n.links.mu.Lock()
	defer n.links.mu.Unlock()
	n.links.opened = append(n.links.opened, opened)
	n.links.closed = append(n.links.closed, closed)
}

// Send sends device v as a message of kind, after every message sent to it
// before, if they are linked.
func (n *Node) Send(device, kind string, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	n.links.mu.Lock()
	defer n.links.mu.Unlock()
	if l := n.links.open[device]; l != nil {
		l.send(message{Kind: kind, Body: body})
	}
	return nil // a device not linked gets everything it needs when the link opens
}

// SendAll sends every linked device v as a message of kind.
func (n *Node) SendAll(kind string, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	n.links.mu.Lock()
	defer n.links.mu.Unlock()
	for _, l := range n.links.open {
		l.send(message{Kind: kind, Body: body})
	}
	return nil
}

// Linked names the devices this one is linked to.
func (n *Node) Linked() []string {
	n.links.mu.Lock()
	defer n.links.mu.Unlock()
	devices := make([]string, 0, len(n.links.open))
	for device := range n.links.open {
		devices = append(devices, device)
	}
	slices.Sort(devices)
	return devices
}

// send queues m behind what waits for l. The caller holds links.mu.
func (l *link) send(m message) {
	select {
	case l.out <- m:
	default:
		_ = l.conn.CloseNow() // too far behind
	}
}

// write writes what is queued for l, in order, until the link closes.
func (n *Node) write(l *link) {
	for m := range l.out {
		ctx, cancel := context.WithTimeout(n.life, linkWait)
		err := wsjson.Write(ctx, l.conn, m)
		cancel()
		if err != nil {
			_ = l.conn.CloseNow()
			return
		}
	}
}

// keepLinked opens a link to each online device of this person that has none, until the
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
			if p.Online && n.owns(p) && n.Name < device && n.startDialing(device) {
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

// startDialing says whether to open a link to device now: it has no link
// and nobody is dialing it yet.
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
	ctx, cancel := context.WithTimeout(n.life, linkWait)
	conn, _, err := websocket.Dial(ctx, n.URL(device, "/link"), &websocket.DialOptions{HTTPClient: n.HTTPClient()})
	cancel()

	n.links.mu.Lock()
	delete(n.links.dialing, device)
	n.links.mu.Unlock()
	if err == nil {
		n.useLink(device, conn)
	}
}

// useLink keeps conn as the link to device until it closes, replacing an
// older one, and hands each message that arrives to its handler.
func (n *Node) useLink(device string, conn *websocket.Conn) {
	conn.SetReadLimit(1 << 20)
	l := &link{conn: conn, out: make(chan message, linkBacklog)}
	n.addLink(device, l)
	go n.write(l)
	go n.keepAlive(conn)
	n.links.mu.Lock()
	opened := n.links.opened
	n.links.mu.Unlock()
	for _, f := range opened {
		if f != nil {
			f(device)
		}
	}
	in := make(chan message, linkBacklog)
	go n.read(conn, in)
	for m := range in {
		n.links.mu.Lock()
		handle := n.links.handlers[m.Kind]
		n.links.mu.Unlock()
		if handle != nil {
			handle(device, m.Body)
		}
	}
	n.dropLink(device, l)
}

// read queues each message that arrives on conn into in, and closes in once
// conn closes. Reading on while a handler is slow keeps the pongs coming.
func (n *Node) read(conn *websocket.Conn, in chan<- message) {
	defer close(in)
	for {
		var m message
		if err := wsjson.Read(n.life, conn, &m); err != nil {
			return
		}
		select {
		case in <- m:
		default:
			_ = conn.CloseNow() // too far behind
			return
		}
	}
}

// keepAlive closes conn once a ping goes unanswered, until conn closes.
func (n *Node) keepAlive(conn *websocket.Conn) {
	ticker := time.NewTicker(linkPing)
	defer ticker.Stop()
	for range ticker.C {
		ctx, cancel := context.WithTimeout(n.life, linkWait)
		err := conn.Ping(ctx)
		cancel()
		if err != nil {
			_ = conn.CloseNow()
			return
		}
	}
}

// addLink keeps l as the link to device, with this device's state as its
// first message: under the state's lock, so no change of it goes ahead.
func (n *Node) addLink(device string, l *link) {
	n.table.mu.Lock()
	body, _ := json.Marshal(n.table.states[n.Name])
	l.out <- message{Kind: "state", Body: body}
	n.links.mu.Lock()
	old := n.links.open[device]
	n.links.open[device] = l
	n.links.mu.Unlock()
	n.table.mu.Unlock()
	if old != nil {
		old.conn.Close(websocket.StatusNormalClosure, "replaced")
	}
}

// dropLink lets go of l, and of what device told over it unless a newer
// link replaced it.
func (n *Node) dropLink(device string, l *link) {
	_ = l.conn.CloseNow()
	n.table.mu.Lock() // as addLink, so a new link's state isn't forgotten
	n.links.mu.Lock()
	current := n.links.open[device] == l
	if current {
		delete(n.links.open, device)
	}
	close(l.out)
	closed := n.links.closed
	n.links.mu.Unlock()
	if !current {
		n.table.mu.Unlock()
		return
	}
	n.forgetState(device)
	n.table.mu.Unlock()
	for _, f := range closed {
		if f != nil {
			f(device)
		}
	}
}
