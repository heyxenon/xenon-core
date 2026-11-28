// Package bind is the one door every app uses to reach the Go code.
//
// Everything crosses as JSON strings, so the same calls work through
// gomobile (Android, Apple), the C library (Windows) and a process of its
// own (Linux).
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

	"github.com/heyxenon/xenon/libxenon"
	"github.com/heyxenon/xenon/libxenon/chats"
	"github.com/heyxenon/xenon/libxenon/control"
	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/providers"
	"github.com/heyxenon/xenon/libxenon/screen"
	"github.com/heyxenon/xenon/libxenon/thinking"
	"github.com/heyxenon/xenon/libxenon/tools"
)

// Host is what the app gives Go to hear from it.
type Host interface {
	// Event tells the app something happened. It is called from a
	// background goroutine, so the app hops to its UI thread itself.
	Event(topic, body string)
	// Radio has this device's Bluetooth do op, a control.Op as JSON, and
	// returns when it is done.
	Radio(op string) error
	// Press presses input, a control.Input as JSON, on this device, in the
	// order given. It may return before the press is done: Android's queues
	// it on its main thread.
	Press(input string) error
	// Frame shows the next frame of device's screen, which this device
	// watches: H.264 in Annex B for the app to decode. It is called from one
	// goroutine per watched device.
	Frame(device string, frame []byte)
	// OpenURL shows a sign-in page in a browser, which the app may close on
	// the event "account".
	OpenURL(url string) error
	// Secret returns what SetSecret kept under name, or "" if nothing is.
	Secret(name string) (string, error)
	// SetSecret keeps secret under name where only this app on this device
	// can read it: the Android Keystore, the keychain, or the system's
	// credential store.
	SetSecret(name, secret string) error
}

// Xenon is the Go side of the app.
type Xenon struct {
	host   Host
	config network.Config
	files  string // the xenon folder, where files sent here arrive
	ctx    context.Context
	cancel context.CancelFunc

	chats    *chats.Chats
	answered chan struct{} // closed when chats.Run returns
	accounts []*providers.Account
	tools    *mcp.Server
	thinking thinking.Config // xenon.json's, which every model's agent starts from
	zone     string          // the device's time zone, e.g. "Asia/Kolkata"
	dir      string          // the device's folder, where local models are kept
	libs     string          // where the app ships llama.cpp, if it does

	joinWithCode bool // the device has no browser to sign in with

	mu       sync.Mutex
	net      *network.Node        // nil until Start joins
	agent    *thinking.Agent      // nil until the model loads
	local    *thinking.LocalModel // set when the model runs on this device
	agentErr error                // why agent is nil
	chosen   int                  // how many models were chosen, the last one in place or loading
	loaded   int                  // the number of the last choice that is in place or failed
	choice   thinking.Model       // the model chosen last
	loadErr  error                // why the model chosen last failed to load, if it did
	thinkOn  string               // the device that answers the chats this one would, or ""
	buddy    *control.Buddy

	controller *control.Controller
	screen     *screen.Screen
	toolCalls  map[string]chan toolResult

	toolControls map[string]*time.Timer // lets go of a device the tools took control of
}

// device is the part of the settings that differs per device.
type device struct {
	Dir      string `json:"dir"`
	Hostname string `json:"hostname"`
	network.State
	Zone  string     `json:"zone"`
	Libs  string     `json:"libs"` // where the app ships llama.cpp, if it does
	Model whoAnswers `json:"model"`
	Tools []string   `json:"tools"` // what this app runs, from the tools folder

	JoinWithCode bool `json:"joinWithCode"` // e.g. a watch, which has no browser
}

// New reads the app's settings, e.g.
// {"dir":"…","hostname":"mac","label":"My Mac","kind":"laptop","platform":"macos",
// "zone":"Asia/Kolkata","model":{"provider":"anthropic","name":"claude-opus-5-5","key":"…"}};
// "model" is what the call "model" takes.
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
	c.Network.Secrets = host
	c.Network.Hostname = d.Hostname
	c.Network.State = d.State
	ctx, cancel := context.WithCancel(context.Background())
	x := &Xenon{host: host, config: c.Network, thinking: c.Thinking, zone: d.Zone, dir: d.Dir, libs: d.Libs, thinkOn: d.Model.ThinkOn, joinWithCode: d.JoinWithCode, files: filepath.Join(d.Dir, "xenon"), ctx: ctx, cancel: cancel, toolCalls: map[string]chan toolResult{}, toolControls: map[string]*time.Timer{}}
	x.accounts = providers.Open(c.Accounts, host, func(s providers.Status) {
		x.send("account", s)
		x.tellSources() // a sign-in or sign-out changes the accounts listed
	})
	x.chats, err = chats.Open(chats.Config{Dir: d.Dir, Device: x.deviceName, Agent: x.thinker, ThinkOn: x.thinksOn, Tell: x.send})
	if err != nil {
		cancel()
		return nil, err
	}
	x.tools, err = tools.Server(tools.Device{
		Platform: d.Platform,
		AppTools: d.Tools,
		RunOnApp: x.runOnApp,
		SelfName: x.selfName,
		Peers:    x.peers,
		Reach:    func(device string) mcp.Transport { return toolsOn{x, device} },
		Files:    x.files,
		Skills:   filepath.Join(d.Dir, "skills"),
		Send:     x.sendFile,
		Allow:    x.allow,
		Screens: tools.Screens{
			StopShowing: x.stopShowing,
			Watch:       x.watchScreen,
			Unwatch:     x.unwatchScreen,
		},
		Bluetooth: tools.Bluetooth{
			Pair:   x.pairKeyboard,
			Forget: x.forgetKeyboard,
			Press:  x.pressForTool,
			State:  x.ownState,
		},
	})
	if err != nil {
		cancel()
		x.chats.Close()
		return nil, err
	}
	if d.Model.Name != "" {
		// A local model can take minutes to download and load, and a bad model
		// setting shouldn't block the network, so load it in the background.
		x.agentErr = errors.New("model is still loading")
		m := x.withSavedKey(d.Model.Model)
		go x.load(m, x.choose(m))
	}
	x.answered = make(chan struct{})
	go func() {
		defer close(x.answered)
		x.chats.Run(ctx)
	}()
	return x, nil
}

// newAgent is an agent that answers with m, and the local model it runs
// when m runs on this device.
func (x *Xenon) newAgent(m thinking.Model) (*thinking.Agent, *thinking.LocalModel, error) {
	zone, err := time.LoadLocation(x.zone)
	if err != nil {
		return nil, nil, err
	}
	c := x.thinking
	c.Chats, c.Zone, c.Model, c.Accounts = x.chats.Service(), zone, m, x.thinkingAccounts()
	c.Tools = ownTools{x}
	c.EssentialTools = tools.Names(tools.Essential)
	c.StandardTools = tools.Names(tools.Essential, tools.Standard)
	if m.Provider != thinking.Local {
		agent, err := thinking.New(c)
		return agent, nil, err
	}
	return x.newLocalAgent(c)
}

// newLocalAgent loads the local model c.Model, which only this device's
// agent uses.
func (x *Xenon) newLocalAgent(c thinking.Config) (*thinking.Agent, *thinking.LocalModel, error) {
	local, err := thinking.LoadLocal(x.ctx, thinking.LocalSource{Dir: x.dir, Libs: x.libs, Model: c.Model.Name})
	if err != nil {
		return nil, nil, err
	}
	agent, err := thinking.NewLocal(c, local)
	if err != nil {
		local.Close()
		return nil, nil, err
	}
	return agent, local, nil
}

// SetBuddy says whether this device can be another device's Bluetooth
// keyboard and mouse: Android 9 and later and Macs can, iPhones can't. A
// buddy is a touchscreen too, the only exact pointer on an iPhone.
func (x *Xenon) SetBuddy(can bool) {
	x.setState(func(s *network.State) { s.Buddy, s.Touch = can, can })
}

// SetPresses says whether this device can press on itself now, e.g. while
// its accessibility service is on.
func (x *Xenon) SetPresses(can bool) {
	x.setState(func(s *network.State) { s.Presses = can })
}

// setState changes this device's state: the one it joins with, and the one
// the others see once it is on the network.
func (x *Xenon) setState(change func(*network.State)) {
	x.mu.Lock()
	defer x.mu.Unlock()
	change(&x.config.State)
	if x.net != nil {
		x.net.SetState(change)
	}
}

// Start joins the network and returns once the device is on it. A device
// that has not signed in yet gets the event "link" to show, or "code" when
// it joins with a code; it can take minutes, so the app calls Start off its
// UI thread.
func (x *Xenon) Start() error {
	x.mu.Lock()
	config := x.config
	x.mu.Unlock()
	x.tellStatus()
	node, err := network.Up(x.ctx, config)
	if err != nil {
		// Off the network, the device answers its chats on its own; on it,
		// it first catches up with the others.
		x.chats.Ready()
	}
	// No internet or no server yet: Up gave up waiting, so try again.
	for err != nil && !errors.Is(err, network.ErrSignIn) && x.ctx.Err() == nil {
		time.Sleep(time.Second)
		node, err = network.Up(x.ctx, config)
	}
	if errors.Is(err, network.ErrSignIn) {
		node, err = x.signIn(config)
	}
	if err != nil {
		if x.ctx.Err() != nil {
			return nil // stopped while joining
		}
		return err
	}
	buddy, err := control.NewBuddy(node, x.config.Dir, x.radio, x.press)
	if err != nil {
		node.Close()
		return err
	}
	screen, err := screen.New(node, x.send, x.host.Frame)
	if err != nil {
		node.Close()
		return err
	}
	routes := http.NewServeMux()
	buddy.Routes(routes)
	screen.Routes(routes)
	x.chats.Routes(routes)
	// Stateless, so there are no sessions to keep or time out.
	routes.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return x.tools },
		&mcp.StreamableHTTPOptions{Stateless: true}))
	routes.HandleFunc("PUT /files/{name}", x.receive)
	if err := node.Serve(routes); err != nil {
		node.Close()
		return err
	}
	x.mu.Lock()
	if x.ctx.Err() != nil { // stopped while serving
		x.mu.Unlock()
		node.Close()
		return nil
	}
	x.net, x.buddy, x.screen = node, buddy, screen
	x.controller = control.NewController(node, buddy, func(target string) { x.send("released", map[string]string{"target": target}) })
	app := x.config.State // what the app set while joining, not the buddy's own fields
	node.SetState(func(s *network.State) { s.Buddy, s.Presses, s.Model = app.Buddy, app.Presses, app.Model })
	x.mu.Unlock()

	x.chats.Join(x.ctx, node, config.PeerPort)
	x.send("up", node)
	node.OnPeers(func(peers []network.Peer) {
		own := node.StateOf(node.Name)
		x.send("peers", peers)
		x.send("state", own)
		x.send("control", control.ViewOf(node.Name, own, peers))
		x.send("status", x.status(peers))
		x.chats.SeePeers(peers)
	})
	node.OnRemoved(func() {
		x.forget(node)
		x.send("removed", nil)
	})
	return nil
}

// Stop takes the device off the network, also while Start is still
// joining, and lets go of whatever it controls, watches or shares. Its keys
// stay for the next Start.
func (x *Xenon) Stop() {
	x.cancel()
	<-x.answered // chats.db stays open until the running turn has ended
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.net != nil {
		x.controller.Close()
		x.screen.Close()
		x.net.Close()
		x.buddy.Close()
	}
	if x.local != nil {
		x.local.Close()
	}
	x.chats.Close()
}

// forget ends a device that is off the network for good, signed out or
// removed. Its chats go with it, it lets go of whatever it controls, watches
// or shares, and its folder is deleted once the databases in it are closed.
func (x *Xenon) forget(node *network.Node) error {
	x.chats.Close()
	x.mu.Lock()
	x.controller.Close()
	x.screen.Close()
	x.buddy.Close()
	x.mu.Unlock()
	return node.Forget(x.config)
}

// Call runs one named call with JSON in and JSON out.
func (x *Xenon) Call(name, args string) (string, error) {
	switch name { // calls that don't need the network
	case "result":
		return x.result(args)
	case "models":
		return x.models()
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
	case "model":
		return x.useModel(args)
	case "sources":
		return x.sources()
	case "source.remove":
		return x.removeSource(args)
	case "accounts":
		return x.accountList()
	case "account.signIn", "account.cancel", "account.signOut":
		return x.accountCall(name, args)
	case "chats":
		return reply(x.chats.List(x.ctx))
	case "history":
		return x.history(args)
	case "queue":
		return x.queue(args)
	case "send":
		return x.sendMessage(args)
	case "stop":
		return x.stop(args)
	case "unqueue":
		return x.unqueue(args)
	case "rename":
		return x.rename(args)
	case "delete":
		return x.deleteChat(args)
	}
	x.mu.Lock()
	node, buddy, controller, screen := x.net, x.buddy, x.controller, x.screen
	x.mu.Unlock()
	if node == nil {
		return "", &words.Word{Key: "devices.not_joined"}
	}
	switch name {
	case "set": // changes only the fields given, e.g. {"label":"My Mac"}
		var err error
		node.SetState(func(s *network.State) {
			next := *s
			if err = json.Unmarshal([]byte(args), &next); err == nil {
				*s = next
			}
		})
		return "{}", err
	case "leave":
		return "{}", x.leave(node, args)
	case "devices.add": // {"code":"482913"} adds the device showing it to this network
		return with(func(a struct{ Code string }) error { return node.Add(x.ctx, x.config.AddURL, a.Code) })(args)
	}
	if do := controlCall(x.ctx, name, buddy, controller); do != nil {
		return do(args)
	}
	if do := screenCall(x.ctx, name, screen); do != nil {
		return do(args)
	}
	return "", fmt.Errorf("no call named %q", name)
}

// with is a call whose JSON args fill an A for do, answering {} or do's error.
func with[A any](do func(A) error) func(args string) (string, error) {
	return func(args string) (string, error) {
		var a A
		if err := json.Unmarshal([]byte(args), &a); err != nil {
			return "", err
		}
		return "{}", do(a)
	}
}

// ShareFrame sends one encoded frame of this device's screen to every
// watcher: H.264 in Annex B, with SPS and PPS before each key frame. micros
// is when it was captured. The app calls it from one thread, once the event
// "encode" asked for frames.
func (x *Xenon) ShareFrame(frame []byte, micros int64) {
	x.mu.Lock()
	screen := x.screen
	x.mu.Unlock()
	screen.Frame(frame, micros)
}

func (x *Xenon) radio(op control.Op) error {
	body, _ := json.Marshal(op)
	return x.host.Radio(string(body))
}

func (x *Xenon) press(in control.Input) error {
	body, _ := json.Marshal(in)
	return x.host.Press(string(body))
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
