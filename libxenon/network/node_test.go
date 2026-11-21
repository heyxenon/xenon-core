package network

import (
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"strings"
	"testing"
	"time"
)

var live = flag.Bool("live", false, "join the real network at heyxenon.store")

const server = "https://heyxenon.store"

// Run with: go test ./network -live -v
//
// Joins two devices to a fresh network, the way the app does, and checks
// that the first hears about the second through OnPeers.
func TestTwoDevices(t *testing.T) {
	if !*live {
		t.Skip("needs the real server; run with -live")
	}

	var network struct{ Key, Owner string }
	post(t, "/join/network", "", `{"device": "one", "device_id": "libxenon-test-one"}`, &network)
	var invite struct{ Code string }
	post(t, "/join/invite", network.Owner, `{}`, &invite)
	var redeemed struct{ Key string }
	post(t, "/join/redeem", "", `{"code": "`+invite.Code+`", "device": "two", "device_id": "libxenon-test-two"}`, &redeemed)

	one := up(t, "one", network.Key)

	// Watch from one, then bring two up: one should hear about it.
	lists := make(chan []Peer, 10)
	one.OnPeers(func(peers []Peer) { lists <- peers })

	two := up(t, "two", redeemed.Key)
	t.Logf("joined %s at %s and %s at %s", one.Name, one.IP, two.Name, two.IP)

	timeout := time.After(30 * time.Second)
	for {
		select {
		case peers := <-lists:
			t.Logf("%s sees %+v", one.Name, peers)
			if len(peers) == 1 && peers[0].Name == two.Name && peers[0].Online {
				return
			}
		case <-timeout:
			t.Fatalf("%s never saw %s online", one.Name, two.Name)
		}
	}
}

func up(t *testing.T, hostname, key string) *Node {
	node, err := Up(context.Background(), Config{
		ControlURL:  server,
		JoinSeconds: 60,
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
	json.NewDecoder(resp.Body).Decode(into)
}
