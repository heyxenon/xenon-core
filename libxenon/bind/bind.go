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
	"path/filepath"
	"sync"
	"time"
	_ "time/tzdata" // iOS has no tz database Go can read

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/mcptoolset"

	"github.com/heyxenon/xenon/libxenon"
	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/thinking"
	"github.com/heyxenon/xenon/libxenon/tools"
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
	files  string // the xenon folder, where files sent here arrive
	ctx    context.Context
	cancel context.CancelFunc

	tools    *mcp.Server
	agent    *thinking.Agent // nil if no model is set or it failed to load
	agentErr error

	mu        sync.Mutex
	net       *network.Node      // nil until Start joins
	cancelAsk context.CancelFunc // nil when no ask is running
	toolCalls map[string]chan toolResult
}

// device is the part of the settings that differs per device.
type device struct {
	Dir      string `json:"dir"`
	Hostname string `json:"hostname"`
	network.State
	Zone  string         `json:"zone"`
	Model thinking.Model `json:"model"`
	Tools []string       `json:"tools"` // what this app runs, from the tools folder
}

// New reads the app's settings, e.g.
// {"dir":"…","hostname":"mac","label":"My Mac","kind":"laptop","platform":"macos",
// "zone":"Asia/Kolkata","model":{"provider":"anthropic","name":"claude-opus-5-5","key":"…"}}.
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
	c.Network.State = d.State
	ctx, cancel := context.WithCancel(context.Background())
	x := &Xenon{host: host, config: c.Network, files: filepath.Join(d.Dir, "xenon"), ctx: ctx, cancel: cancel, toolCalls: map[string]chan toolResult{}}
	x.tools, err = tools.Server(tools.Device{
		Platform: d.Platform,
		AppTools: d.Tools,
		RunOnApp: x.runOnApp,
		Peers:    x.peers,
		Reach:    func(device string) mcp.Transport { return toolsOn{x, device} },
		Files:    x.files,
		Skills:   filepath.Join(d.Dir, "skills"),
		Send:     x.sendFile,
		Allow:    x.allow,
	})
	if err != nil {
		cancel()
		return nil, err
	}
	if d.Model.Name != "" {
		// A bad model setting shouldn't block the network; report it on the first ask.
		x.agent, x.agentErr = x.newAgent(c.Thinking, d)
	}
	return x, nil
}

func (x *Xenon) newAgent(c thinking.Config, d device) (*thinking.Agent, error) {
	zone, err := time.LoadLocation(d.Zone)
	if err != nil {
		return nil, err
	}
	own, err := mcptoolset.New(mcptoolset.Config{Transport: ownTools{x}})
	if err != nil {
		return nil, err
	}
	c.Dir, c.Zone, c.Model = d.Dir, zone, d.Model
	c.Toolsets = []tool.Toolset{own}
	c.EssentialTools = tools.Names(tools.Essential)
	c.StandardTools = tools.Names(tools.Essential, tools.Standard)
	return thinking.New(c)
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
		if x.ctx.Err() != nil {
			return nil // stopped while joining
		}
		return err
	}
	mux := http.NewServeMux()
	// Stateless, so there are no sessions to keep or time out.
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return x.tools },
		&mcp.StreamableHTTPOptions{Stateless: true}))
	mux.HandleFunc("PUT /files/{name}", x.receive)
	if err := node.Serve(mux); err != nil {
		node.Close()
		return err
	}
	x.mu.Lock()
	if x.ctx.Err() != nil { // stopped while serving
		x.mu.Unlock()
		node.Close()
		return nil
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
	switch name { // calls that don't need the network
	case "result":
		return x.result(args)
	case "models":
		body, err := json.Marshal(thinking.Models())
		return string(body), err
	case "ask":
		return x.ask(args)
	case "stop":
		x.mu.Lock()
		defer x.mu.Unlock()
		if x.cancelAsk != nil {
			x.cancelAsk()
		}
		return "{}", nil
	}
	x.mu.Lock()
	node := x.net
	x.mu.Unlock()
	if node == nil {
		return "", errors.New("not on the network yet")
	}
	switch name {
	case "set": // changes only the fields given, e.g. {"label":"Gokul's Mac"}
		var err error
		node.SetState(func(s *network.State) {
			next := *s
			if err = json.Unmarshal([]byte(args), &next); err == nil {
				*s = next
			}
		})
		return "{}", err
	case "leave":
		return "{}", node.Leave(x.ctx, x.config)
	}
	return "", fmt.Errorf("no call named %q", name)
}

func (x *Xenon) send(topic string, v any) {
	body, _ := json.Marshal(v)
	x.host.Event(topic, string(body))
}
