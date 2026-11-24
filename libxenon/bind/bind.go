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
	_ "time/tzdata" // iOS has no tz database Go can read

	"github.com/heyxenon/xenon/libxenon"
	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/thinking"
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

	mu        sync.Mutex
	net       *network.Node        // nil until Start joins
	up        chan struct{}        // closed once Start joins
	agent     *thinking.Agent      // nil until the model loads
	local     *thinking.LocalModel // set when the model runs on this device
	agentErr  error                // why agent is nil
	cancelAsk context.CancelFunc   // nil when no ask is running
}

// device is the part of the settings that differs per device.
type device struct {
	Dir      string `json:"dir"`
	Hostname string `json:"hostname"`
	network.State
	Zone  string         `json:"zone"`
	Libs  string         `json:"libs"` // where the app ships llama.cpp, if it does
	Model thinking.Model `json:"model"`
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
	x := &Xenon{host: host, config: c.Network, ctx: ctx, cancel: cancel, up: make(chan struct{})}
	if d.Model.Name != "" {
		// A local model can take minutes to download and load, and a bad model
		// setting shouldn't block the network, so load it in the background.
		x.agentErr = errors.New("model is still loading")
		go x.load(c.Thinking, d)
	}
	return x, nil
}

// load loads the model and sends "model", with "error" if it failed.
func (x *Xenon) load(c thinking.Config, d device) {
	agent, local, err := x.newAgent(c, d)
	x.mu.Lock()
	stopped := x.ctx.Err() != nil
	if !stopped {
		x.agent, x.local, x.agentErr = agent, local, err
	}
	x.mu.Unlock()
	if stopped {
		if local != nil {
			local.Close()
		}
		return
	}
	state := map[string]string{}
	if err != nil {
		state["error"] = err.Error()
	}
	x.send("model", state)
}

func (x *Xenon) newAgent(c thinking.Config, d device) (*thinking.Agent, *thinking.LocalModel, error) {
	zone, err := time.LoadLocation(d.Zone)
	if err != nil {
		return nil, nil, err
	}
	c.Dir, c.Zone, c.Model = d.Dir, zone, d.Model
	if d.Model.Provider != thinking.Local {
		agent, err := thinking.New(c)
		return agent, nil, err
	}
	return x.newLocalAgent(c, d)
}

// newLocalAgent serves the local model on the network, so the other devices
// can use it too; this device reaches it the same way, once it has joined.
func (x *Xenon) newLocalAgent(c thinking.Config, d device) (*thinking.Agent, *thinking.LocalModel, error) {
	local, err := thinking.LoadLocal(x.ctx, thinking.LocalSource{Dir: d.Dir, Libs: d.Libs, Model: d.Model.Name})
	if err != nil {
		return nil, nil, err
	}
	select {
	case <-x.up:
	case <-x.ctx.Done():
		local.Close()
		return nil, nil, x.ctx.Err()
	}
	x.mu.Lock()
	node := x.net
	x.mu.Unlock()
	agent, err := thinking.NewLocal(c, thinking.Served{
		Model:  local,
		URL:    fmt.Sprintf("http://%s:%d/v1", node.Name, x.config.PeerPort),
		Client: node.HTTPClient(),
	})
	if err != nil {
		local.Close()
		return nil, nil, err
	}
	return agent, local, nil
}

// serveModel answers other devices, and this one, with the local model.
func (x *Xenon) serveModel(w http.ResponseWriter, r *http.Request) {
	x.mu.Lock()
	local := x.local
	x.mu.Unlock()
	if local == nil {
		http.Error(w, "No model runs on this device.", http.StatusNotFound)
		return
	}
	local.ServeHTTP(w, r)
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
	mux.HandleFunc("POST /v1/chat/completions", x.serveModel)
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
	close(x.up)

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
	if x.local != nil {
		x.local.Close()
	}
}

// Call runs one named call with JSON in and JSON out.
func (x *Xenon) Call(name, args string) (string, error) {
	switch name { // calls that don't need the network
	case "models":
		return reply(thinking.Models(), nil)
	case "search_models": // {"query":"qwen"} gives GGUF repos on Hugging Face
		var in struct{ Query string }
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return "", err
		}
		return reply(thinking.SearchModels(x.ctx, in.Query))
	case "quants": // {"repo":"unsloth/Qwen3.5-0.8B-GGUF"} gives local model names, e.g. "unsloth/Qwen3.5-0.8B-GGUF:Q4_0"
		var in struct{ Repo string }
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return "", err
		}
		return reply(thinking.Quants(x.ctx, in.Repo))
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

// reply is a call's answer: v as JSON, unless err.
func reply(v any, err error) (string, error) {
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(v)
	return string(body), err
}

func (x *Xenon) send(topic string, v any) {
	body, _ := json.Marshal(v)
	x.host.Event(topic, string(body))
}
