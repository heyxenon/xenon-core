// Package bind is the one door every app uses to reach the Go code.
//
// Everything crosses as JSON strings, so the same calls work through
// gomobile (Android, Apple), the C library (Windows) and a process of its
// own (Linux).
package bind

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"
	_ "time/tzdata" // iOS has no tz database Go can read

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon-core/libxenon"
	"github.com/heyxenon/xenon-core/libxenon/chats"
	"github.com/heyxenon/xenon-core/libxenon/control"
	"github.com/heyxenon/xenon-core/libxenon/files"
	"github.com/heyxenon/xenon-core/libxenon/internal/secrets"
	"github.com/heyxenon/xenon-core/libxenon/internal/update"
	"github.com/heyxenon/xenon-core/libxenon/internal/usage"
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/permissions"
	"github.com/heyxenon/xenon-core/libxenon/plugins"
	"github.com/heyxenon/xenon-core/libxenon/providers"
	"github.com/heyxenon/xenon-core/libxenon/screen"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
	"github.com/heyxenon/xenon-core/libxenon/thinking/lend"
	"github.com/heyxenon/xenon-core/libxenon/tools"
	"github.com/heyxenon/xenon-core/libxenon/voice"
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
	// Speech plays the next sound of xenon's natural voice: 24 kHz mono
	// float32 little-endian, in order with the events "speak" and "hush".
	Speech(pcm []byte)
	// Played is how much of what xenon said the person has heard since the
	// last "hush": the samples of Speech played, and the characters of what
	// the events "speak" said.
	Played() int64
	secrets.Store
}

// Xenon is the Go side of the app.
type Xenon struct {
	host     Host
	config   network.Config
	files    string           // the xenon folder, where files sent here arrive
	platform network.Platform // whose settings say how to turn notices on
	ctx      context.Context
	cancel   context.CancelFunc

	chats    *chats.Chats
	answered chan struct{} // closed when chats.Run returns
	accounts []*providers.Account
	tools    *tools.Tools
	plugins  *plugins.Plugins
	thinking thinking.Config // xenon.jsonc's, which every model's agent starts from
	voice    voice.Config    // xenon.jsonc's
	update   update.Config   // xenon.jsonc's, where newer builds are listed
	zone     string          // the device's time zone, e.g. "Asia/Kolkata"
	dir      string          // the device's folder, where local models are kept
	libs     string          // where the app ships llama-server, if it does
	local    localModel      // the model this device runs, if it runs one
	hearing  *hearing        // the mic and talk mode

	usage        *usage.Usage // counts how xenon is used, while the person shares
	usageDevices usageDevices

	joinWithCode bool // the device has no browser to sign in with

	starting sync.Mutex // held while Start runs

	mu       sync.Mutex
	net      *network.Node   // nil until Start joins
	agent    *thinking.Agent // nil when nothing answers
	agentErr error           // why agent is nil
	model    thinking.Model  // the model agent answers with, or the one that failed
	answerer string          // the device that answers the chats this one would, or ""
	buddy    *control.Buddy

	lentSeen map[string]network.Lent // what the peers lend, by device, as the app last heard

	borrowedWindow int // the window the borrowed model's agent was built with

	controller *control.Controller
	screen     *screen.Screen
	toolCalls  map[string]chan toolResult

	toolHolds *holds // the devices the tools took control of
	asking    *permissions.Asking
}

// device is the part of the settings that differs per device.
type device struct {
	Dir      string `json:"dir"`
	Files    string `json:"files"` // where files sent here arrive, such as Downloads: one the person sees, outside Dir, which leaving deletes
	Hostname string `json:"hostname"`
	network.State
	Zone  string     `json:"zone"`
	Libs  string     `json:"libs"` // where the app ships llama-server, if it does
	Model whoAnswers `json:"model"`
	Tools []string   `json:"tools"` // what this app runs, from the tools folder
	Hears []string   `json:"hears"` // the events this app tells plugins of, such as "notice"
	// NoticeReply is whether this app's notices can show a reply box.
	NoticeReply bool `json:"noticeReply"`

	JoinWithCode bool `json:"joinWithCode"` // e.g. a watch, which has no browser

	Version  string `json:"version"`  // the app's version, for usage counts
	Language string `json:"language"` // the person's language tag, e.g. "en-IN"
	Source   string `json:"source"`   // how the app was installed, e.g. "sideload"
	Scheme   string `json:"scheme"`   // the app's own links, e.g. "xenon"; each build of an app on one device has its own
}

// New reads the app's settings, e.g.
// {"dir":"…","files":"…/Downloads","hostname":"mac","label":"My Mac","kind":"laptop","platform":"macos",
// "zone":"Asia/Kolkata","model":{"provider":"anthropic","name":"claude-opus-5-5","key":"…"}};
// "model" is what the call "model" takes.
func New(settings string, host Host) (*Xenon, error) {
	var d device
	if err := json.Unmarshal([]byte(settings), &d); err != nil {
		return nil, err
	}
	if d.Files == "" {
		return nil, errors.New("the settings name no files folder, where files sent here arrive")
	}
	// tsnet keeps a little log state; by default it looks in system folders
	// an app can't write to.
	os.Setenv("TS_LOGS_DIR", d.Dir)
	// Go's local zone is UTC on Android, which plugins' dates would show.
	if runtime.GOOS == "android" {
		time.Local = zoneOf(d.Zone)
	}
	c, err := libxenon.LoadConfig()
	if err != nil {
		return nil, err
	}
	c.Network.Dir = d.Dir
	c.Network.Secrets = host
	c.Network.Hostname = d.Hostname
	c.Network.State = d.State
	ctx, cancel := context.WithCancel(context.Background())
	x := &Xenon{host: host, config: c.Network, thinking: c.Thinking, voice: c.Voice, update: c.Update, zone: d.Zone, dir: d.Dir, libs: d.Libs, joinWithCode: d.JoinWithCode, files: d.Files, platform: d.Platform, ctx: ctx, cancel: cancel, toolCalls: map[string]chan toolResult{}}
	// Files sent here once arrived in the network folder, which leaving deletes.
	files.Folder{Dir: d.Files}.MoveFrom(filepath.Join(d.Dir, "xenon"))
	// Beside the network folder, which leaving the network deletes: the choice and the install's id outlive it.
	x.usage = usage.Open(usage.Options{
		Config: c.Usage,
		Device: usage.Device{Platform: string(d.Platform), Kind: string(d.Kind), Version: d.Version, Language: d.Language},
		File:   filepath.Join(filepath.Dir(d.Dir), "usage.json"),
		Source: d.Source,
	})
	x.toolHolds = newHolds(toolIdle, x.releaseFromTools)
	x.asking = x.newAsking()
	c.Accounts = slices.DeleteFunc(c.Accounts, func(a providers.Config) bool { return slices.Contains(accountsLeftOut, a.ID) })
	x.accounts = providers.Open(c.Accounts, host, template.URL(cmp.Or(d.Scheme, "xenon")+"://"), func(s providers.Status) {
		x.send("account", s)
		x.tellSources() // a sign-in or sign-out changes the accounts listed
	})
	x.plugins = &plugins.Plugins{Dir: filepath.Join(d.Dir, "plugins"), Zone: zoneOf(d.Zone), Hears: d.Hears, NoticeReply: d.NoticeReply, Tell: x.tellPlugins, Post: x.postNotice, Tools: ownTools{x}, Think: x.think, Self: x.deviceName, ThinksHere: x.thinksHere, Call: x.callPeer}
	x.hearing = newHearing(x)
	x.chats, err = chats.Open(chats.Config{Dir: d.Dir, Device: x.deviceName, Agent: x.ownAgent, Answerer: x.answererName, Tell: x.tell, Wake: x.wake})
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
		Plugins:  x.plugins,

		Permissions: x.asking,
		Ask:         x.ask,
		Screens: tools.Screens{
			StopShowing: x.stopShowing,
			Watch:       x.watchScreen,
			Unwatch:     x.unwatchScreen,
			Shows:       x.screenShows,
			Picture:     x.screenPicture,
		},
		Bluetooth: tools.Bluetooth{
			Press: x.pressForTool,
			State: x.ownState,
		},
	})
	if err != nil {
		cancel()
		x.chats.Close()
		return nil, err
	}
	x.startWith(d.Model)
	go x.plugins.Run(ctx)
	x.answered = make(chan struct{})
	go func() {
		defer close(x.answered)
		x.chats.Run(ctx)
	}()
	return x, nil
}

// think starts a chat with text, which the device's model answers as it
// answers the person.
func (x *Xenon) think(ctx context.Context, text string) error {
	_, err := x.chats.Send(ctx, "", text, "")
	return err
}

// thinksHere reports whether this device's own model answers its chats,
// not another device's, whether it answers them all or lends its model.
func (x *Xenon) thinksHere() bool {
	x.mu.Lock()
	_, borrowed := lend.DeviceOf(x.model.Provider)
	x.mu.Unlock()
	on := x.answererName()
	return (on == "" || on == x.deviceName()) && !borrowed
}

// zoneOf is the device's time zone, or the system's when Go can't read it.
func zoneOf(name string) *time.Location {
	zone, err := time.LoadLocation(name)
	if err != nil {
		return time.Local
	}
	return zone
}

// newAgent is an agent that answers with m.
func (x *Xenon) newAgent(m thinking.Model) (*thinking.Agent, error) {
	c, err := x.agentConfig(m)
	if err != nil {
		return nil, err
	}
	if device, ok := lend.DeviceOf(m.Provider); ok {
		return x.borrow(c, device, x.lentWindow(device, m.Name))
	}
	return thinking.New(c)
}

// agentConfig is the config of an agent that answers with m.
func (x *Xenon) agentConfig(m thinking.Model) (thinking.Config, error) {
	zone, err := time.LoadLocation(x.zone)
	if err != nil {
		return thinking.Config{}, err
	}
	c := x.thinking
	c.Chats, c.Zone, c.Model, c.Accounts, c.Endpoints = x.chats.Service(), zone, m, x.thinkingAccounts(), x.endpointsByProvider()
	c.Tools = ownTools{x}
	c.Guard = x.plugins.Guard
	c.EssentialTools = tools.Names(tools.Essential)
	c.StandardTools = tools.Names(tools.Essential, tools.Standard)
	return c, nil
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
	x.starting.Lock() // a second call waits, then finds the device joined
	defer x.starting.Unlock()
	x.mu.Lock()
	config, joined := x.config, x.net != nil
	x.mu.Unlock()
	if joined {
		return nil
	}
	x.tellStatus()
	node, err := network.Up(x.ctx, config)
	if err != nil {
		// Off the network, the device answers its chats on its own; on it,
		// it first catches up with the others.
		x.chats.Ready()
	}
	// No internet or no server yet: Up gave up waiting, so try again. Any
	// other failure, such as keys that can't be read, wouldn't pass by itself.
	for errors.Is(err, context.DeadlineExceeded) && x.ctx.Err() == nil {
		select {
		case <-x.ctx.Done():
		case <-time.After(time.Second):
			node, err = network.Up(x.ctx, config)
		}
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
	// Beside the network folder, not in it: a bond outlives leaving the network, which deletes that folder.
	buddy, err := control.NewBuddy(node, filepath.Dir(x.config.Dir), x.radio, x.press)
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
	node.Routes(routes)
	buddy.Routes(routes)
	screen.Routes(routes)
	x.chats.Routes(routes)
	x.tools.Routes(routes)
	x.plugins.Routes(routes)
	lend.NewLender(x.lendable, x.lendBusy).Routes(routes)
	x.chats.Join(x.ctx, node)
	x.hearing.join(node)
	node.Handle(pluginsKind, x.pluginsChangedElsewhere)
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
	paused := x.plugins.Paused()
	node.SetState(func(s *network.State) {
		s.Buddy, s.Presses, s.Model, s.Lends, s.Front, s.Offering = app.Buddy, app.Presses, app.Model, app.Lends, app.Front, app.Offering
		s.PluginsPaused, s.PluginsPausedAt = paused.On, paused.At
		s.Hears = x.plugins.Hears
	})
	x.mu.Unlock()
	go buddy.Show()

	x.send("up", node)
	presence := &presence{x: x}
	node.OnPeers(func(peers []network.Peer) {
		own := node.StateOf(node.Name)
		x.send("peers", peers)
		x.send("state", own)
		x.send("control", control.ViewOf(node.Name, own, peers))
		x.send("status", x.status(peers))
		x.followLenders(peers)
		x.followPause(peers)
		presence.heard(peers)
		x.countPeers(peers)
		go x.learnBells(peers)
	})
	node.OnRemoved(func() {
		_ = x.forget(node)
		x.send("removed", nil)
	})
	return nil
}

// learnBells keeps the secrets of the doorbells among peers in the app's
// secrets, where its app checks their rings with them, and learns which
// peers this keyboard is bonded with, and their platforms.
func (x *Xenon) learnBells(peers []network.Peer) {
	buddy, _, err := x.controlNow()
	if err != nil {
		return
	}
	buddy.LearnPlatforms(peers)
	ctx, cancel := context.WithTimeout(x.ctx, bellWait)
	defer cancel()
	_ = buddy.LearnBells(ctx, peers, x.host)
	buddy.Learn(peers)
}

// bellWait is how long fetching a doorbell's secret may take.
const bellWait = 10 * time.Second

// Stop takes the device off the network, also while Start is still
// joining, and lets go of whatever it controls, watches or shares. Its keys
// stay for the next Start.
func (x *Xenon) Stop() {
	x.cancel()
	<-x.answered // chats.db stays open until the running turn has ended
	x.closeLocal()
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.net != nil {
		x.controller.Close()
		x.screen.Close()
		x.net.Close()
		x.buddy.Close()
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
	case "model":
		return x.setWhoAnswers(args)
	case "sources":
		return x.sources()
	case "endpoint.presets":
		return reply(x.thinking.EndpointPresets, nil)
	case "endpoint.models": // {"url","protocol","key"}; the models the server lists, or none
		return x.endpointModels(args)
	case "endpoint.add":
		return x.addEndpoint(args)
	case "source.remove":
		return x.removeSource(args)
	case "lending": // answers {"on":true}: whether this device lends the model it runs to the others
		return reply(map[string]bool{"on": x.lending()}, nil)
	case "lending.set": // {"on":false}
		return with(func(a struct{ On bool }) error { return x.setLending(a.On) })(args)
	case "start_model":
		return x.startModel()
	case "stop_model":
		return x.stopModel()
	case "model_ended": // iPhone: {"why":"…"}, once the app's llama-server ended
		return x.modelEnded(args)
	case "update": // {"platform":"android","build":7,"metered":false,"now":false}
		return answering(func(a update.Ask) (update.Ready, error) {
			return update.Check(x.ctx, x.update, filepath.Join(x.dir, "update"), a)
		})(args)
	case "need.answer": // e.g. {"id":"…","allow":true}, the person's answer to the card in the event "need"
		return with(func(a struct {
			ID    string
			Allow bool
		}) error {
			return x.asking.Answer(a.ID, a.Allow)
		})(args)
	case "usage": // answers {"share":false,"offered":true}; a store build offers no sharing, so its app hides the switch
		return reply(map[string]bool{"share": x.usage.Sharing(), "offered": usage.Offered}, nil)
	case "usage.share": // {"on":true}
		return with(func(a struct{ On bool }) error { x.usage.Share(a.On); return nil })(args)
	case "accounts":
		return x.accountList()
	case "account.signIn": // {"provider":"chatgpt"}; can take minutes
		a, err := x.account(args)
		if err != nil {
			return "", err
		}
		status, err := a.SignIn(x.ctx)
		if err == nil {
			x.usage.Count("service_connected", map[string]any{"service": status.Provider})
		}
		return reply(status, err)
	case "account.cancel": // ends every sign-in under way, as the app may not know which
		for _, a := range x.accounts {
			a.Cancel()
		}
		return "{}", nil
	case "account.signOut": // {"provider":"chatgpt"}
		a, err := x.account(args)
		if err != nil {
			return "", err
		}
		return "{}", a.SignOut()
	}
	if do := voiceCall(name, x.hearing); do != nil {
		return do(args)
	}
	if name == "stop" {
		x.hearing.talk.Hush()
		x.hearing.caller.Hush()
	}
	if do := chatCall(x.ctx, name, x.chats); do != nil {
		return do(args)
	}
	if name == "set" { // changes only the fields given, e.g. {"label":"My Mac"}
		if err := json.Unmarshal([]byte(args), &network.State{}); err != nil {
			return "", err
		}
		// setState runs this on each copy of the state, so it must not fail.
		x.setState(func(s *network.State) { _ = json.Unmarshal([]byte(args), s) })
		return "{}", nil
	}
	if do := x.pluginCall(name); do != nil {
		return do(args)
	}
	x.mu.Lock()
	node, buddy, controller, screen := x.net, x.buddy, x.controller, x.screen
	x.mu.Unlock()
	if node == nil {
		return "", &words.Word{Key: "devices.not_joined"}
	}
	switch name {
	case "leave":
		return "{}", x.leave(node, args)
	case "devices.add": // {"code":"482913"} adds the device showing it to this network
		return with(func(a struct{ Code string }) error { return node.Add(x.ctx, x.config.MemberURL, a.Code) })(args)
	case "devices.remove": // {"device":"old-phone"} takes that device off this network
		return with(func(a struct{ Device string }) error { return node.Remove(x.ctx, x.config.MemberURL, a.Device) })(args)
	case "network.delete": // {}; once the person says yes, deletes this network for good, every device of it and the person's account; each then hears "removed"
		return with(func(struct{}) error { return x.deleteNetwork(node) })(args)
	case "report": // {"answer","note"}; sends xenon an answer the person reported, with their note, on their Send
		return with(func(r network.Report) error { return node.SendReport(x.ctx, x.config.MemberURL, r) })(args)
	}
	if do := controlCall(x.ctx, name, buddy, controller, x.toolHolds); do != nil {
		return do(args)
	}
	if do := screenCall(x.ctx, name, screen); do != nil {
		return do(args)
	}
	return "", fmt.Errorf("no call named %q", name)
}

// with is a call whose JSON args fill an A for do, answering {} or do's error.
func with[A any](do func(A) error) func(args string) (string, error) {
	return answering(func(a A) (struct{}, error) { return struct{}{}, do(a) })
}

// answering is a call whose JSON args fill an A for do, answering what do
// gives as JSON.
func answering[A, R any](do func(A) (R, error)) func(args string) (string, error) {
	return func(args string) (string, error) {
		var a A
		if err := json.Unmarshal([]byte(args), &a); err != nil {
			return "", err
		}
		return reply(do(a))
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

// press hands in to the app, once it said it can press on this device.
func (x *Xenon) press(in control.Input) error {
	x.mu.Lock()
	can := x.config.State.Presses
	x.mu.Unlock()
	if !can {
		return &words.Word{Key: "control.cant_press_here"}
	}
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
