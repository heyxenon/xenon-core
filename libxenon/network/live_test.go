package network

import (
	"context"
	"flag"
	"io"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"
)

var live = flag.Bool("live", false, "join the real network at heyxenon.store")

// Run with: go test ./network -live -v
//
// Two devices join a fresh network the way the app does, the second by
// switching from a network of its own. The first hears
// about the second and calls it, directly and through the proxy; then the
// second is removed and notices, and the first leaves.
func TestTwoDevices(t *testing.T) {
	if !*live {
		t.Skip("needs the real server; run with -live")
	}
	ctx := context.Background()

	oneConfig := config(t, "one")
	created, err := CreateNetwork(ctx, oneConfig, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Remove(ctx, oneConfig, created.Token, created.Name) })
	code, err := Invite(ctx, oneConfig, created.Token)
	if err != nil {
		t.Fatal(err)
	}
	// two starts in a network of its own, then switches to one's.
	twoConfig := config(t, "two")
	alone, err := CreateNetwork(ctx, twoConfig, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Redeem(ctx, twoConfig, "AAAA-AAAA-AAAA-AAAA", alone.Token); err == nil {
		t.Fatal("a made-up code was accepted")
	} else {
		t.Logf("made-up code: %v", err)
	}
	if _, err := Invite(ctx, twoConfig, alone.Token); err != nil {
		t.Fatalf("a wrong code took two out of its network: %v", err)
	}
	redeemed, err := Redeem(ctx, twoConfig, code, alone.Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Invite(ctx, twoConfig, alone.Token); err == nil {
		t.Fatal("two switched, but its old network still takes its token")
	}
	t.Log("two switched networks; its old token no longer works")

	one := up(t, oneConfig, created.Key)
	lists := make(chan []Peer, 10)
	one.OnPeers(func(peers []Peer) { lists <- peers })

	two := up(t, twoConfig, redeemed.Key)
	t.Logf("joined %s at %s and %s at %s", one.Name, one.IP, two.Name, two.IP)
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
	err = two.Serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("hello " + Caller(r)))
	}))
	if err != nil {
		t.Fatal(err)
	}
	hello, err := one.HelloOf(ctx, two.Name)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s says hello: %+v", two.Name, hello)
	if hello != twoConfig.Hello {
		t.Fatalf("got %+v", hello)
	}

	said := get(t, one.ts.HTTPClient(), "http://"+two.Name+":8790/")
	t.Logf("%s answered %s: %q", two.Name, one.Name, said)
	if said != "hello "+one.Name {
		t.Fatalf("got %q", said)
	}

	// An app that isn't Go reaches two the same way, through one's proxy.
	addr, password, err := one.Proxy()
	if err != nil {
		t.Fatal(err)
	}
	said = get(t, socks(addr, password), "http://"+two.Name+":8790/")
	t.Logf("through the proxy at %s, %s answered: %q", addr, two.Name, said)
	if said != "hello "+one.Name {
		t.Fatalf("got %q", said)
	}
	if _, err := socks(addr, "wrong").Get("http://" + two.Name + ":8790/"); err == nil {
		t.Fatal("the proxy let in a caller with the wrong password")
	}

	removed := make(chan bool, 1)
	two.OnRemoved(func() { removed <- true })
	if err := Remove(ctx, oneConfig, created.Token, redeemed.Name); err != nil {
		t.Fatal(err)
	}
	select {
	case <-removed:
		t.Logf("%s noticed it was removed", two.Name)
		if err := two.Forget(twoConfig); err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("%s never noticed it was removed", two.Name)
	}

	if err := one.Leave(ctx, oneConfig, created); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(oneConfig.Dir); !os.IsNotExist(err) {
		t.Fatalf("%s left but its keys are still in %s", one.Name, oneConfig.Dir)
	}
	t.Logf("%s left and its keys are gone", one.Name)
}

func config(t *testing.T, hostname string) Config {
	return Config{
		ControlURL:  "https://heyxenon.store",
		JoinSeconds: 60,
		PeerPort:    8790,
		Hostname:    hostname,
		DeviceID:    "libxenon-test-" + hostname,
		Dir:         t.TempDir(),
		Hello:       Hello{Label: "Test " + hostname, Kind: Laptop, Platform: MacOS},
	}
}

func up(t *testing.T, c Config, key string) *Node {
	node, err := Up(context.Background(), c, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { node.Close() })
	return node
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
