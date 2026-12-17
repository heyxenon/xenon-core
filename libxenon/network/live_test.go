package network

import (
	"context"
	"flag"
	"testing"
	"time"
)

var live = flag.Bool("live", false, "join the real network at heyxenon.store")

// Run with: go test ./network -live -run Ask -v
//
// A device without a key asks to join. Open the link it prints and sign in;
// the device then joins the network of whoever signed in.
func TestAsk(t *testing.T) {
	if !*live {
		t.Skip("needs the real server and a person to sign in; run with -live")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	c := config(t, "asker")
	node, err := Ask(ctx, c, func(link string) {
		t.Logf("sign in at %s", link)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = node.Forget(c) }()
	t.Logf("signed in: joined as %s at %s", node.Name, node.IP)
}

func config(t *testing.T, hostname string) Config {
	return Config{
		ControlURL:  "https://heyxenon.store",
		JoinSeconds: 60,
		PeerPort:    8790,
		Hostname:    hostname,
		Dir:         t.TempDir(),
		State:       State{Label: "Test " + hostname, Kind: Laptop, Platform: MacOS},
	}
}
