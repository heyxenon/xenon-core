package network

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"testing"
	"time"

	"tailscale.com/net/netns"
	"tailscale.com/tailcfg"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

// Two devices sign in to the same person's network on a control server
// running inside the test, so no real server or person is needed. The first
// hears about the second and calls it; then
// the first leaves, and the second is cut off and notices.
func TestTwoDevices(t *testing.T) {
	control := startControl(t)
	ctx := context.Background()

	one, oneConfig := ask(t, control, "one")
	lists := make(chan []Peer, 10)
	one.OnPeers(func(peers []Peer) { lists <- peers })

	two, twoConfig := ask(t, control, "two")
	timeout := time.After(30 * time.Second)
	for seen := false; !seen; {
		select {
		case peers := <-lists:
			seen = len(peers) == 1 && peers[0].Name == two.Name && peers[0].Online
		case <-timeout:
			t.Fatalf("%s never saw %s online", one.Name, two.Name)
		}
	}

	// two answers on the peer port; one calls it by name.
	err := two.Serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("hello " + Caller(r)))
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err := one.fetchState(ctx, two.Name); err != nil {
		t.Fatal(err)
	}
	if state := one.StateOf(two.Name); !reflect.DeepEqual(state, twoConfig.State) {
		t.Fatalf("%s says its state is %+v", two.Name, state)
	}

	said := get(t, one.ts.HTTPClient(), "http://"+two.Name+":8790/")
	if said != "hello "+one.Name {
		t.Fatalf("%s answered %q", two.Name, said)
	}
	_, ip6 := two.ts.TailscaleIPs()
	said = get(t, one.ts.HTTPClient(), "http://"+netip.AddrPortFrom(ip6, 8790).String()+"/")
	if said != "hello "+one.Name {
		t.Fatalf("%s answered %q on its IPv6 address", two.Name, said)
	}

	if err := one.Leave(ctx, oneConfig); err != nil {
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

// A device that joined comes back with Up, as the same device, without
// signing in again.
func TestUpAgain(t *testing.T) {
	control := startControl(t)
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
	control := startControl(t)
	one, _ := ask(t, control, "one")
	calls := make(chan bool, 10)
	one.OnPeers(func([]Peer) { calls <- true })
	<-calls // the first list
	one.SetState(func(s *State) { s.Sharing = true })
	select {
	case <-calls:
	case <-time.After(10 * time.Second):
		t.Fatal("OnPeers never heard this device's own change")
	}
	one.SetState(func(s *State) { s.Sharing = true }) // the same again: nothing to tell
	select {
	case <-calls:
		t.Fatal("OnPeers was called for a change that changed nothing")
	case <-time.After(time.Second):
	}
}

// startControl runs a control server and a relay inside the test, set up
// the way tsnet's own tests do. Every device that signs in belongs to the
// same person, and every joined device is reported online, as a real server
// does for a device that is connected.
func startControl(t *testing.T) *testcontrol.Server {
	netns.SetEnabled(false)
	t.Cleanup(func() { netns.SetEnabled(true) })

	control := &testcontrol.Server{
		DERPMap:          integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1"),
		DNSConfig:        &tailcfg.DNSConfig{Proxied: true},
		MagicDNSDomain:   "xenon.test",
		RequireAuth:      true,
		AllNodesSameUser: true,
		AllOnline:        true,
		Logf:             logger.Discard,
	}
	control.HTTPTestServer = httptest.NewServer(control)
	t.Cleanup(control.HTTPTestServer.Close)
	return control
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
