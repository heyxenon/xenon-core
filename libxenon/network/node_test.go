package network

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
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
// hears about the second and calls it, directly and through the proxy; then
// the first leaves, and the second is cut off and notices.
func TestTwoDevices(t *testing.T) {
	control := startControl(t)
	ctx := context.Background()

	one, oneConfig := ask(t, control, "one")
	lists := make(chan []Peer, 10)
	one.OnPeers(func(peers []Peer) { lists <- peers })

	two, twoConfig := ask(t, control, "two")
	t.Logf("joined %s at %s and %s at %s", one.Name, one.IP, two.Name, two.IP)
	if one.Account.Email == "" || one.Account != two.Account {
		t.Fatalf("one person signed both in, but they say %+v and %+v", one.Account, two.Account)
	}
	timeout := time.After(30 * time.Second)
	for seen := false; !seen; {
		select {
		case peers := <-lists:
			t.Logf("%s sees %+v", one.Name, peers)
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
	hello, err := one.HelloOf(ctx, two.Name)
	if err != nil {
		t.Fatal(err)
	}
	if hello != twoConfig.Hello {
		t.Fatalf("%s says hello %+v", two.Name, hello)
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

	// An app that isn't Go reaches two the same way, through one's proxy.
	addr, password, err := one.Proxy()
	if err != nil {
		t.Fatal(err)
	}
	said = get(t, socks(addr, password), "http://"+two.Name+":8790/")
	if said != "hello "+one.Name {
		t.Fatalf("through the proxy, %s answered %q", two.Name, said)
	}
	if _, err := socks(addr, "wrong").Get("http://" + two.Name + ":8790/"); err == nil {
		t.Fatal("the proxy let in a caller with the wrong password")
	}

	if err := one.Leave(ctx, oneConfig); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(oneConfig.Dir); !os.IsNotExist(err) {
		t.Fatalf("%s left but its keys are still in %s", one.Name, oneConfig.Dir)
	}

	// The server stops accepting two's keys, as when the person removes it.
	removed := make(chan bool, 1)
	two.OnRemoved(func() { removed <- true })
	control.SetExpireAllNodes(true)
	select {
	case <-removed:
		if err := two.Forget(twoConfig); err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("%s never noticed it was removed", two.Name)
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

// A device the server no longer accepts is told to sign in again at once,
// not after Up's time limit.
func TestUpSignIn(t *testing.T) {
	control := startControl(t)
	node, c := ask(t, control, "one")
	status, err := node.lc.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	node.Close()
	dropped := control.Node(status.Self.PublicKey)
	dropped.KeyExpiry = time.Now().Add(-time.Minute)
	control.UpdateNode(dropped)

	start := time.Now()
	_, err = Up(context.Background(), c)
	if !errors.Is(err, ErrSignIn) {
		t.Fatalf("got %v, want ErrSignIn", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("took %s to say so", took)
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

func socks(addr, password string) *http.Client {
	return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{
		Scheme: "socks5", User: url.UserPassword("tsnet", password), Host: addr,
	})}}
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
