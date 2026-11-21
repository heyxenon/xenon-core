package network

import (
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"strings"
	"testing"
)

var live = flag.Bool("live", false, "join the real network at heyxenon.store")

// Run with: go test ./network -live
func TestUp(t *testing.T) {
	if !*live {
		t.Skip("needs the real server; run with -live")
	}

	// Make a fresh network, the same way the app does, to get a key.
	resp, err := http.Post("https://heyxenon.store/join/network", "application/json",
		strings.NewReader(`{"device": "test", "device_id": "libxenon-test"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var joined struct {
		Key string `json:"key"`
	}
	json.NewDecoder(resp.Body).Decode(&joined)

	node, err := Up(context.Background(), Config{
		ControlURL:  "https://heyxenon.store",
		JoinSeconds: 60,
		Hostname:    "test",
		Dir:         t.TempDir(),
	}, joined.Key)
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()

	t.Logf("joined as %s at %s", node.Name, node.IP)
	if node.Name == "" || node.IP == "" {
		t.Fatalf("got name %q and IP %q", node.Name, node.IP)
	}
}
