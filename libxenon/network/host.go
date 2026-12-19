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
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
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

// Origin is whom a call acts for: the host its agent runs on, and whether
// that agent is a store build's.
type Origin struct {
	Host  string `json:"host"`
	Store bool   `json:"store"`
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
	own := n.StateOf(n.Name)
	return Origin{Host: own.Host, Store: own.Store}
}

// originOf is whom r acts for, as its caller says: the origin of the call
// it makes r for, or its own. A caller too old to say is taken as its
// WhoIs name's state tells.
func (n *Node) originOf(r *http.Request, caller string) Origin {
	var carried Origin
	if json.Unmarshal([]byte(r.Header.Get(originHeader)), &carried) == nil {
		return carried
	}
	return Origin{Host: n.HostOf(caller), Store: n.StateOf(caller).Store}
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

// MayAct fails unless acting on target, a device of the network, for the
// call ctx serves keeps two rules: a store build's agent never acts on its
// own host, and this device acts on itself only for its own agent and for
// devices on other hosts. Each refuses when it can't tell.
func (n *Node) MayAct(ctx context.Context, target string) error {
	o, remote := OriginOf(ctx)
	if !remote {
		o = n.ownOrigin()
	}
	return mayAct(o, remote, target == n.Name, n.HostOf(target), n.Label(target))
}

// mayAct is MayAct for an origin o, remote or this device's own agent,
// acting on a device, this one or not, on host.
func mayAct(o Origin, remote, here bool, host, device string) error {
	switch {
	case o.Store && host != "" && host == o.Host:
		return &words.Word{Key: "control.own_device", Args: words.Args{"device": device}}
	case o.Store && (host == "" || o.Host == ""):
		return &words.Word{Key: "control.cant_tell_device", Args: words.Args{"device": device}}
	case remote && here && (o.Host == "" || host == "" || o.Host == host):
		return &words.Word{Key: "control.caller_beside"}
	}
	return nil
}
