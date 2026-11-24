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
	"github.com/heyxenon/xenon/libxenon/control"
	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/screen"
	"github.com/heyxenon/xenon/libxenon/thinking"
)

// Host is what the app gives Go to hear from it.
type Host interface {
	// Event tells the app something happened. It is called from a
	// background goroutine, so the app hops to its UI thread itself.
	Event(topic, body string)
	// Radio has this device's Bluetooth do op, a control.Op as JSON, and
	// returns when it is done.
	Radio(op string) error
	// Press presses input, a control.Input as JSON, on this device, and
	// returns when it is done.
	Press(input string) error
	// Frame shows the next frame of device's screen, which this device
	// watches: H.264 in Annex B for the app to decode. It is called from one
	// goroutine per watched device.
	Frame(device string, frame []byte)
}

// Xenon is the Go side of the app.
type Xenon struct {
	host   Host
	config network.Config
	ctx    context.Context
	cancel context.CancelFunc

	agent    *thinking.Agent // nil if no model is set or it failed to load
	agentErr error

	mu    sync.Mutex
	net   *network.Node // nil until Start joins
	buddy *control.Buddy

	controller *control.Controller
	screen     *screen.Screen
	cancelAsk  context.CancelFunc // nil when no ask is running
}

// device is the part of the settings that differs per device.
type device struct {
	Dir      string `json:"dir"`
	Hostname string `json:"hostname"`
	network.State
	Zone  string         `json:"zone"`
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
	x := &Xenon{host: host, config: c.Network, ctx: ctx, cancel: cancel}
	if d.Model.Name != "" {
		// A bad model setting shouldn't block the network; report it on the first ask.
		x.agent, x.agentErr = newAgent(c.Thinking, d)
	}
	return x, nil
}

func newAgent(c thinking.Config, d device) (*thinking.Agent, error) {
	zone, err := time.LoadLocation(d.Zone)
	if err != nil {
		return nil, err
	}
	c.Dir, c.Zone, c.Model = d.Dir, zone, d.Model
	return thinking.New(c)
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
// that has not signed in yet gets the event "link" to show; it can take
// minutes, so the app calls Start off its UI thread.
func (x *Xenon) Start() error {
	x.mu.Lock()
	config := x.config
	x.mu.Unlock()
	node, err := network.Up(x.ctx, config)
	// No internet or no server yet: Up gave up waiting, so try again.
	for err != nil && !errors.Is(err, network.ErrSignIn) && x.ctx.Err() == nil {
		time.Sleep(time.Second)
		node, err = network.Up(x.ctx, config)
	}
	if errors.Is(err, network.ErrSignIn) {
		shown := func(link string) { x.send("link", map[string]string{"link": link}) }
		node, err = network.Ask(x.ctx, config, shown)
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
	routes.Handle("/press/", buddy.Routes())
	routes.Handle("/pair/", buddy.Routes())
	routes.Handle("/forget/", buddy.Routes())
	routes.Handle("/screen", screen.Routes())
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
	node.SetState(func(s *network.State) { s.Buddy, s.Presses = app.Buddy, app.Presses })
	x.mu.Unlock()

	x.send("up", node)
	node.OnPeers(func(peers []network.Peer) {
		own := node.StateOf(node.Name)
		x.send("peers", peers)
		x.send("state", own)
		x.send("control", control.ViewOf(node.Name, own, peers))
	})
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
	node, buddy, controller, screen := x.net, x.buddy, x.controller, x.screen
	x.mu.Unlock()
	if node == nil {
		return "", errors.New("not on the network yet")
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
		return "{}", node.Leave(x.ctx, x.config)
	case "state": // this device's own state, as the others see it, e.g. {"buddyFor":["iphone"],"sharing":true,…}
		body, _ := json.Marshal(node.StateOf(node.Name))
		return string(body), nil
	case "pair": // e.g. {"device":"iphone","bluetooth":"iPhone"}; returns once accepted on both. With "buddy":"s26", that device pairs instead
		var a struct{ Device, Bluetooth, Buddy string }
		if err := json.Unmarshal([]byte(args), &a); err != nil {
			return "", err
		}
		if a.Buddy != "" && a.Buddy != node.Name {
			return "{}", control.Ask(x.ctx, node, a.Buddy, "/pair/"+a.Device, a.Bluetooth)
		}
		return "{}", buddy.Pair(a.Device, a.Bluetooth)
	case "forget": // e.g. {"device":"iphone"}; with "buddy":"s26", that device forgets it instead
		var a struct{ Device, Buddy string }
		if err := json.Unmarshal([]byte(args), &a); err != nil {
			return "", err
		}
		if a.Buddy != "" && a.Buddy != node.Name {
			return "{}", control.Ask(x.ctx, node, a.Buddy, "/forget/"+a.Device, "")
		}
		return "{}", buddy.Forget(a.Device)
	case "control": // e.g. {"target":"iphone"}; the event "released" says when it ends
		var a struct{ Target string }
		if err := json.Unmarshal([]byte(args), &a); err != nil {
			return "", err
		}
		return "{}", controller.Control(x.ctx, a.Target)
	case "press": // e.g. {"target":"iphone","text":"hi"}
		var a struct {
			Target string
			control.Input
		}
		if err := json.Unmarshal([]byte(args), &a); err != nil {
			return "", err
		}
		return "{}", controller.Press(x.ctx, a.Target, a.Input)
	case "share": // e.g. {"on":true} while the app captures this screen; the events "encode" and "keyframe" ask it for frames
		var a struct{ On bool }
		if err := json.Unmarshal([]byte(args), &a); err != nil {
			return "", err
		}
		screen.Share(a.On)
		return "{}", nil
	case "watch": // e.g. {"device":"s26"}; frames come to Host.Frame, then the event "unwatched"
		var a struct{ Device string }
		if err := json.Unmarshal([]byte(args), &a); err != nil {
			return "", err
		}
		return "{}", screen.Watch(x.ctx, a.Device)
	case "unwatch": // e.g. {"device":"s26"}
		var a struct{ Device string }
		if err := json.Unmarshal([]byte(args), &a); err != nil {
			return "", err
		}
		screen.Unwatch(a.Device)
		return "{}", nil
	case "release": // e.g. {"target":"iphone"}
		var a struct{ Target string }
		if err := json.Unmarshal([]byte(args), &a); err != nil {
			return "", err
		}
		controller.Release(a.Target)
		return "{}", nil
	}
	return "", fmt.Errorf("no call named %q", name)
}

// ShareFrame sends one encoded frame of this device's screen to every
// watcher: H.264 in Annex B, with SPS and PPS before each key frame. micros
// is when it was captured. The app calls it from one thread, once "share" is
// on and the event "encode" asked for frames.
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

func (x *Xenon) send(topic string, v any) {
	body, _ := json.Marshal(v)
	x.host.Event(topic, string(body))
}
