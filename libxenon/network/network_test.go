package network

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/nettest"
	"tailscale.com/tstest/integration/testcontrol"
)

// Two devices sign in to the same person's network on a control server
// running inside the test, so no real server or person is needed. The first
// links to the second and learns its state; then
// the first leaves, and the second is cut off and notices.
func TestTwoDevices(t *testing.T) {
	control := nettest.Control(t)
	ctx := context.Background()

	one, oneConfig := ask(t, control, "one")
	two, twoConfig := ask(t, control, "two")
	for _, n := range []*Node{one, two} {
		routes := http.NewServeMux()
		n.Routes(routes)
		routes.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("hello " + Caller(r)))
		})
		if err := n.Serve(routes); err != nil {
			t.Fatal(err)
		}
	}

	// one links to two, which tells it its state over the link.
	lists := make(chan []Peer, 10)
	one.OnPeers(func(peers []Peer) { lists <- peers })
	timeout := time.After(30 * time.Second)
	for seen := false; !seen; {
		select {
		case peers := <-lists:
			seen = len(peers) == 1 && peers[0].Online && reflect.DeepEqual(peers[0].State, two.StateOf(two.Name))
		case <-timeout:
			t.Fatalf("%s never saw %s online with its state", one.Name, two.Name)
		}
	}

	said := get(t, one.HTTPClient(), "http://"+two.Name+":8790/")
	if said != "hello "+one.Name {
		t.Fatalf("%s answered %q", two.Name, said)
	}
	_, ip6 := two.ts.TailscaleIPs()
	said = get(t, one.HTTPClient(), "http://"+netip.AddrPortFrom(ip6, 8790).String()+"/")
	if said != "hello "+one.Name {
		t.Fatalf("%s answered %q on its IPv6 address", two.Name, said)
	}

	if err := one.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	if err := one.Forget(oneConfig); err != nil {
		t.Fatal(err)
	}

	// The server stops accepting two's keys, as when the person removes it.
	// testcontrol can't delete a node; expiring its keys looks the same to it.
	status, err := two.lc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	removed := make(chan bool, 1)
	two.OnRemoved(func() { removed <- true })
	dropped := control.Node(status.Self.PublicKey)
	dropped.KeyExpiry = time.Now().Add(-time.Minute)
	control.UpdateNode(dropped)
	select {
	case <-removed:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s never noticed it was removed", two.Name)
	}
	two.Close()
	if _, err := Up(ctx, twoConfig); !errors.Is(err, ErrSignIn) {
		t.Fatalf("Up after removal: got %v, want ErrSignIn", err)
	}
	if err := two.Forget(twoConfig); err != nil {
		t.Fatal(err)
	}
}

// Changes of a device's state reach a linked device in the order they were
// made, however fast they come.
func TestStatesArriveInOrder(t *testing.T) {
	control := nettest.Control(t)
	one, _ := ask(t, control, "one")
	two, _ := ask(t, control, "two")
	heard := make(chan string, 200)
	two.Handle("state", func(from string, body json.RawMessage) {
		var s State
		_ = json.Unmarshal(body, &s)
		heard <- s.Label
		two.hearState(from, body)
	})
	for _, n := range []*Node{one, two} {
		routes := http.NewServeMux()
		n.Routes(routes)
		if err := n.Serve(routes); err != nil {
			t.Fatal(err)
		}
	}
	for deadline := time.Now().Add(30 * time.Second); len(one.Linked()) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s never linked to %s", one.Name, two.Name)
		}
	}
	const changes = 100
	for i := 1; i <= changes; i++ {
		one.SetState(func(s *State) { s.Label = strconv.Itoa(i) })
	}
	last := 0
	for last < changes {
		select {
		case label := <-heard:
			i, _ := strconv.Atoi(label)
			if label != "Test one" && i <= last {
				t.Fatalf("%s heard change %d after %d", two.Name, i, last)
			}
			last = max(last, i)
		case <-time.After(10 * time.Second):
			t.Fatalf("%s heard changes up to %d of %d", two.Name, last, changes)
		}
	}
}

// A device that joined comes back with Up, as the same device, without
// signing in again.
func TestUpAgain(t *testing.T) {
	control := nettest.Control(t)
	first, c := ask(t, control, "one")
	first.Close()

	again, err := Up(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { again.Close() })
	if again.Name != first.Name || again.IP != first.IP {
		t.Fatalf("came back as %s at %s, not %s at %s", again.Name, again.IP, first.Name, first.IP)
	}
}

// A change to this device's own state reaches OnPeers, though no peer changed.
func TestOwnChangeReachesOnPeers(t *testing.T) {
	control := nettest.Control(t)
	one, _ := ask(t, control, "one")
	calls := make(chan bool, 10)
	one.OnPeers(func([]Peer) { calls <- true })
	<-calls // the first list
	one.SetState(func(s *State) { s.Presses = true })
	select {
	case <-calls:
	case <-time.After(10 * time.Second):
		t.Fatal("OnPeers never heard this device's own change")
	}
	one.SetState(func(s *State) { s.Presses = true }) // the same again: nothing to tell
	select {
	case <-calls:
		t.Fatal("OnPeers was called for a change that changed nothing")
	case <-time.After(time.Second):
	}
}

// ask joins a device through Ask, signing in as soon as it shows a link.
func ask(t *testing.T, control *testcontrol.Server, hostname string) (*Node, Config) {
	c := config(t, hostname)
	c.ControlURL = control.HTTPTestServer.URL
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	node, err := Ask(ctx, c, func(link string) { control.CompleteAuth(link) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { node.Close() })
	return node, c
}

func get(t *testing.T, client *http.Client, url string) string {
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}

// A device that drops off without closing its link, as when its app is
// killed, loses its link within seconds, so a new one can open when it comes
// back.
func TestDeadLinkCloses(t *testing.T) {
	linkPing = 100 * time.Millisecond
	control := nettest.Control(t)
	one, _ := ask(t, control, "one")
	two, _ := ask(t, control, "two")
	for _, n := range []*Node{one, two} {
		routes := http.NewServeMux()
		n.Routes(routes)
		if err := n.Serve(routes); err != nil {
			t.Fatal(err)
		}
	}
	for deadline := time.Now().Add(30 * time.Second); len(one.Linked()) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s never linked to %s", one.Name, two.Name)
		}
	}
	dropped := time.Now()
	two.Close()
	for len(one.Linked()) > 0 {
		if time.Since(dropped) > 30*time.Second {
			t.Fatalf("%s still holds its link to %s", one.Name, two.Name)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
