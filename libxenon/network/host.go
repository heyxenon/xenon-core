package network

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"tailscale.com/tailcfg"

	"github.com/heyxenon/xenon-core/libxenon/internal/secrets"
)

// A device's host is told by an ID of its own, never by its name: a name
// goes stale on a rename or a reinstall, and two apps on one phone have two.

// hostPorts is how many loopback ports from Config.HostPort the xenon apps
// of one device try, so a few run side by side.
const hostPorts = 8

// hostSeed is this install's own host ID: its DeviceID, which outlives a
// reinstall, hashed with the network, so one device has unrelated IDs in
// two networks.
func hostSeed(kept secrets.Store, network tailcfg.UserID) string {
	id := rand.Text()
	if kept != nil {
		if device, err := DeviceID(kept); err == nil {
			id = device
		}
	}
	mac := hmac.New(sha256.New, []byte(id))
	fmt.Fprint(mac, network)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:16])
}

// listenBeside tells this node's network address on the first free loopback
// port from n.hostPort, where the other xenon apps of this device find it,
// until the node closes.
func (n *Node) listenBeside() {
	for port := n.hostPort; port < n.hostPort+hostPorts; port++ {
		listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			continue
		}
		n.besidePort = port
		context.AfterFunc(n.life, func() { listener.Close() })
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				fmt.Fprintln(conn, n.IP)
				conn.Close()
			}
		}()
		return
	}
}

// beside lists the network addresses the other xenon apps of this device
// tell on its loopback.
func (n *Node) beside() []netip.Addr {
	var found []netip.Addr
	for port := n.hostPort; port < n.hostPort+hostPorts; port++ {
		if port == n.besidePort {
			continue
		}
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 100*time.Millisecond)
		if err != nil {
			continue
		}
		// ponytail: another program on the port that never answers holds this up a second each time.
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		line, _ := bufio.NewReader(conn).ReadString('\n')
		conn.Close()
		if ip, err := netip.ParseAddr(strings.TrimSpace(line)); err == nil {
			found = append(found, ip)
		}
	}
	return found
}

// besideEvery is how often this node looks for xenon apps beside it, so one
// that starts later is turned away soon; each look is a few loopback dials.
const besideEvery = 15 * time.Second

// lookBeside looks for the xenon apps beside this one now and every
// besideEvery, as well as at each change of the peers, until the node closes.
func (n *Node) lookBeside() {
	for {
		if peers, err := n.Peers(n.life); err == nil {
			n.agreeHost(peers)
		}
		select {
		case <-n.life.Done():
			return
		case <-time.After(besideEvery):
		}
	}
}

// agreeHost tells the least of this install's host ID and those of the
// xenon apps beside it in this network, so all of them tell the same one.
// Until each has told its state, and when the others can't find this one,
// the host is "": unknown, so nothing acts on a guess.
func (n *Node) agreeHost(peers []Peer) {
	if n.hostPort == 0 {
		return
	}
	host := n.seed
	if n.besidePort == 0 {
		host = ""
	}
	for _, ip := range n.beside() {
		i := slices.IndexFunc(peers, func(p Peer) bool { return p.IP == ip })
		if i >= 0 {
			n.besideIs(peers[i].Name)
		}
		switch {
		case i < 0: // another network's
		case !n.knows(peers[i].Name):
			host = ""
		case peers[i].State.Host != "" && host != "": // "" waits for this one's
			host = min(host, peers[i].State.Host)
		}
	}
	n.SetState(func(s *State) { s.Host = host })
}

// besideIs keeps device as another xenon app of this device, for good.
func (n *Node) besideIs(device string) {
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	n.table.beside[device] = true
}

// knows says whether device told its state over a link that is open now.
func (n *Node) knows(device string) bool {
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	_, ok := n.table.states[device]
	return ok
}

// HostOf is device's host as it last told it, this device's too, also once
// it went offline, or "" when unknown.
func (n *Node) HostOf(device string) string {
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	if state, ok := n.table.states[device]; ok {
		return state.Host
	}
	return n.table.hosts[device]
}

// Origin is whom a call acts for: the agent's device and the host it runs on.
type Origin struct {
	Node string `json:"node"`
	Host string `json:"host"`
}

// originHeader carries a call's Origin to the next device, so a call that
// one device makes for another's still counts as that other's.
const originHeader = "Xenon-Origin"

type originKey struct{}

// OriginOf is the origin of the call ctx serves, when it came from another
// device; a call this device's own agent makes has none.
func OriginOf(ctx context.Context) (Origin, bool) {
	o, ok := ctx.Value(originKey{}).(Origin)
	return o, ok
}

// WithOrigin is ctx serving a call that came from another device for o.
func WithOrigin(ctx context.Context, o Origin) context.Context {
	return context.WithValue(ctx, originKey{}, o)
}

// ownOrigin is this device's agent as an origin.
func (n *Node) ownOrigin() Origin {
	return Origin{Node: n.Name, Host: n.HostOf(n.Name)}
}

// originOf is whom r acts for, as its caller says: the origin of the call
// it makes r for, or its own. A caller too old to say is taken as its
// WhoIs name's state tells.
func (n *Node) originOf(r *http.Request, caller string) Origin {
	var carried Origin
	if json.Unmarshal([]byte(r.Header.Get(originHeader)), &carried) == nil {
		return carried
	}
	return Origin{Node: caller, Host: n.HostOf(caller)}
}

// originTransport says on each request whom it acts for: the origin of the
// call it is made for, or this device's own agent.
type originTransport struct {
	http.RoundTripper
	node *Node
}

func (t originTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	o, ok := OriginOf(r.Context())
	if !ok {
		o = t.node.ownOrigin()
	}
	carried, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	r = r.Clone(r.Context())
	r.Header.Set(originHeader, string(carried))
	return t.RoundTripper.RoundTrip(r)
}

// forBeside says whether a call from caller for o acts for another xenon app
// of this device: one found on its loopback, or one that tells this host.
// Such an app, as a store build, must not act here through this one. A host
// that isn't known yet, as at the start or from an older version, counts as
// another device's.
func (n *Node) forBeside(caller string, o Origin) bool {
	n.table.mu.Lock()
	defer n.table.mu.Unlock()
	if n.table.beside[caller] || o.Node != n.Name && n.table.beside[o.Node] {
		return true
	}
	host := n.table.states[n.Name].Host
	return o.Node != n.Name && o.Host != "" && o.Host == host
}
