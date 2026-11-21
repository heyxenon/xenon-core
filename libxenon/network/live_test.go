package network

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

var live = flag.Bool("live", false, "join the real network at heyxenon.store")

const server = "https://heyxenon.store"

// Run with: go test ./network -live -v
//
// Joins two devices to a fresh network the way the app does, checks that the
// first hears about the second and can call it, then removes the second and
// checks it notices.
// Both devices are removed from the server at the end.
func TestTwoDevices(t *testing.T) {
	if !*live {
		t.Skip("needs the real server; run with -live")
	}

	var network struct{ Key, Owner, Name string }
	post(t, "/join/network", "", `{"device": "one", "device_id": "libxenon-test-one"}`, &network)
	t.Cleanup(func() { post(t, "/join/remove", network.Owner, `{"device": "`+network.Name+`"}`, nil) })
	var invite struct{ Code string }
	post(t, "/join/invite", network.Owner, `{}`, &invite)
	var redeemed struct{ Key, Name string }
	post(t, "/join/redeem", "", `{"code": "`+invite.Code+`", "device": "two", "device_id": "libxenon-test-two"}`, &redeemed)

	one := up(t, "one", network.Key)
	lists := make(chan []Peer, 10)
	one.OnPeers(func(peers []Peer) { lists <- peers })

	two := up(t, "two", redeemed.Key)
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
	err := two.Serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("hello " + Caller(r)))
	}))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := one.ts.HTTPClient().Get("http://" + two.Name + ":8790/")
	if err != nil {
		t.Fatal(err)
	}
	said, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	t.Logf("%s answered %s: %q", two.Name, one.Name, said)
	if string(said) != "hello "+one.Name {
		t.Fatalf("got %q", said)
	}

	// An app that isn't Go reaches two the same way, through one's proxy.
	addr, password, err := one.Proxy()
	if err != nil {
		t.Fatal(err)
	}
	viaProxy := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{
		Scheme: "socks5", User: url.UserPassword("tsnet", password), Host: addr,
	})}}
	resp, err = viaProxy.Get("http://" + two.Name + ":8790/")
	if err != nil {
		t.Fatal(err)
	}
	said, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	t.Logf("through the proxy at %s, %s answered: %q", addr, two.Name, said)
	if string(said) != "hello "+one.Name {
		t.Fatalf("got %q", said)
	}

	// Without the password, the proxy turns callers away.
	stranger := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{
		Scheme: "socks5", User: url.UserPassword("tsnet", "wrong"), Host: addr,
	})}}
	if _, err := stranger.Get("http://" + two.Name + ":8790/"); err == nil {
		t.Fatal("the proxy let in a caller with the wrong password")
	} else {
		t.Logf("wrong password: %v", err)
	}

	removed := make(chan bool, 1)
	two.OnRemoved(func() { removed <- true })
	post(t, "/join/remove", network.Owner, `{"device": "`+redeemed.Name+`"}`, nil)
	select {
	case <-removed:
		t.Logf("%s noticed it was removed", two.Name)
	case <-time.After(10 * time.Second):
		t.Fatalf("%s never noticed it was removed", two.Name)
	}
}

func up(t *testing.T, hostname, key string) *Node {
	node, err := Up(context.Background(), Config{
		ControlURL:  server,
		JoinSeconds: 60,
		PeerPort:    8790,
		Hostname:    hostname,
		Dir:         t.TempDir(),
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { node.Close() })
	return node
}

func post(t *testing.T, path, owner, body string, into any) {
	req, _ := http.NewRequest("POST", server+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if owner != "" {
		req.Header.Set("Authorization", "Bearer "+owner)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %s", path, resp.Status)
	}
	if into != nil {
		json.NewDecoder(resp.Body).Decode(into)
	}
}
