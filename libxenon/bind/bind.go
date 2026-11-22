// Package bind is the one door every app uses to reach the Go code.
//
// Everything crosses as JSON strings, so the same calls work through
// gomobile (Android, Apple) and through the C library (Windows, Linux).
package bind

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/heyxenon/xenon/libxenon"
	"github.com/heyxenon/xenon/libxenon/network"
)

// Host is what the app gives Go to hear from it.
type Host interface {
	// Event tells the app something happened. It is called from a
	// background goroutine, so the app hops to its UI thread itself.
	Event(topic, body string)
}

// Xenon is the Go side of the app.
type Xenon struct {
	host   Host
	config network.Config
	ctx    context.Context
	cancel context.CancelFunc

	mu  sync.Mutex
	net *network.Node // nil until Start joins
}

// device is the part of the settings that differs per device.
type device struct {
	Dir      string `json:"dir"`
	Hostname string `json:"hostname"`
	network.Hello
}

// New reads the app's settings, e.g.
// {"dir":"…","hostname":"mac","label":"My Mac","kind":"laptop","platform":"macos"}.
func New(settings string, host Host) (*Xenon, error) {
	var d device
	if err := json.Unmarshal([]byte(settings), &d); err != nil {
		return nil, err
	}
	// tsnet keeps a little log state; by default it looks in system folders
	// an app can't write to.
	os.Setenv("TS_LOGS_DIR", d.Dir)
	c, err := libxenon.LoadConfig()
	if err != nil {
		return nil, err
	}
	c.Network.Dir = d.Dir
	c.Network.Hostname = d.Hostname
	c.Network.Hello = d.Hello
	ctx, cancel := context.WithCancel(context.Background())
	return &Xenon{host: host, config: c.Network, ctx: ctx, cancel: cancel}, nil
}

// Start joins the network and returns once the device is on it. A device
// that has not signed in yet gets the event "link" to show; it can take
// minutes, so the app calls Start off its UI thread.
func (x *Xenon) Start() error {
	node, err := network.Up(x.ctx, x.config)
	// No internet or no server yet: Up gave up waiting, so try again.
	for err != nil && !errors.Is(err, network.ErrSignIn) && x.ctx.Err() == nil {
		time.Sleep(time.Second)
		node, err = network.Up(x.ctx, x.config)
	}
	if errors.Is(err, network.ErrSignIn) {
		shown := func(link string) { x.send("link", map[string]string{"link": link}) }
		node, err = network.Ask(x.ctx, x.config, shown)
	}
	if err != nil {
		return err
	}
	if err := node.Serve(http.NotFoundHandler()); err != nil {
		node.Close()
		return err
	}
	x.mu.Lock()
	if x.ctx.Err() != nil { // Stop came while joining
		x.mu.Unlock()
		node.Close()
		return x.ctx.Err()
	}
	x.net = node
	x.mu.Unlock()

	x.send("up", node)
	node.OnPeers(func(peers []network.Peer) { x.send("peers", peers) })
	node.OnRemoved(func() {
		node.Forget(x.config)
		x.send("removed", nil)
	})
	return nil
}

// Stop takes the device off the network, also while Start is still
// joining. Its keys stay for the next Start.
func (x *Xenon) Stop() {
	x.cancel()
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.net != nil {
		x.net.Close()
	}
}

// Call runs one named call with JSON in and JSON out.
func (x *Xenon) Call(name, args string) (string, error) {
	x.mu.Lock()
	node := x.net
	x.mu.Unlock()
	if node == nil {
		return "", errors.New("not on the network yet")
	}
	switch name {
	case "hello":
		var in struct{ Peer string }
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return "", err
		}
		hello, err := node.HelloOf(x.ctx, in.Peer)
		if err != nil {
			return "", err
		}
		body, err := json.Marshal(hello)
		return string(body), err
	case "leave":
		return "{}", node.Leave(x.ctx, x.config)
	}
	return "", fmt.Errorf("no call named %q", name)
}

func (x *Xenon) send(topic string, v any) {
	body, _ := json.Marshal(v)
	x.host.Event(topic, string(body))
}
