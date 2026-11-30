package bind

import (
	"context"
	"net/url"
	"sync"
	"time"

	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/plugins"
)

// listWait is how long a device gets to list its plugins, so an away one
// doesn't hold up the page.
const listWait = 3 * time.Second

// pluginCall is the plugins call named name, or nil if there's none. A call
// with a device acts on that device's plugins, through its routes.
func (x *Xenon) pluginCall(name string) func(args string) (string, error) {
	p, ctx := x.plugins, x.ctx
	switch name {
	case "plugins": // {}; gives [Plugin], by title, as plugins/README.md says
		return answering(func(struct{}) ([]plugins.Plugin, error) { return p.List() })
	case "plugins.everywhere": // {}; gives Everywhere
		return answering(func(struct{}) (everywhere, error) { return x.everywhere(ctx), nil })
	case "plugins.pause": // e.g. {"on":true}, on every device
		return with(func(a struct{ On bool }) error { return x.pausePlugins(plugins.Pause{On: a.On, At: time.Now()}) })
	case "plugin.on": // e.g. {"device":"mac","name":"evening-ring","on":true}
		return with(func(a pluginArgs) error {
			return x.onDevice(ctx, a.Device, "PUT", a.path("/on"), a.On, nil, func() error { return p.SetOn(a.Name, a.On) })
		})
	case "plugin.run": // e.g. {"name":"evening-ring"}
		return with(func(a pluginArgs) error {
			return x.onDevice(ctx, a.Device, "POST", a.path("/run"), nil, nil, func() error { return p.RunNow(ctx, a.Name) })
		})
	case "plugin.remove": // e.g. {"name":"evening-ring"}
		return with(func(a pluginArgs) error {
			return x.onDevice(ctx, a.Device, "DELETE", a.path(""), nil, nil, func() error { return p.Remove(a.Name) })
		})
	case "plugin.runs": // e.g. {"device":"mac","name":"evening-ring"}; gives [Ran], newest first
		return answering(func(a pluginArgs) (runs []plugins.Ran, err error) {
			err = x.onDevice(ctx, a.Device, "GET", a.path("/runs"), nil, &runs, func() error { runs, err = p.Runs(a.Name); return err })
			return runs, err
		})
	case "plugin.answer": // e.g. {"plugin":"drink-water","notice":"…","button":"Done"}
		return with(func(a plugins.Answer) error { return p.Answer(ctx, a) })
	case "plugin.signal": // e.g. {"name":"leaving-home","text":"…","from":"Shortcuts"}, from this device
		return with(func(s plugins.Signal) error { s.Hop = 0; return p.Hear(ctx, s) })
	case "plugins.due": // {}; the app's alarm woke Go for the next schedule, as plugins.next said
		return with(func(struct{}) error { p.Due(ctx); return nil })
	case "plugin.event": // e.g. {"kind":"screen","state":"locked"}
		return with(func(e plugins.Event) error { return p.Heard(ctx, e) })
	}
	return nil
}

type pluginArgs struct {
	Device string // "" or this device's name for this one
	Name   string
	On     bool
}

func (a pluginArgs) path(rest string) string { return "/plugins/" + url.PathEscape(a.Name) + rest }

// onDevice runs here when device is this one, and otherwise calls its route.
func (x *Xenon) onDevice(ctx context.Context, device, method, path string, in, out any, here func() error) error {
	node, err := x.node()
	if device == "" || err == nil && device == node.Name {
		return here()
	}
	if err != nil {
		return err
	}
	return node.Call(ctx, device, method, path, in, out)
}

// everywhere is every device's plugins, for the person's one Plugins page.
type everywhere struct {
	Paused  bool            `json:"paused"`
	Devices []devicePlugins `json:"devices"` // this device first
}

type devicePlugins struct {
	Device  string           `json:"device"`
	Online  bool             `json:"online"`
	Plugins []plugins.Plugin `json:"plugins"`           // none while it is away
	Problem string           `json:"problem,omitempty"` // a Word, as JSON
}

func (x *Xenon) everywhere(ctx context.Context) everywhere {
	all := everywhere{Paused: x.plugins.Paused().On}
	own, err := x.plugins.List()
	here := devicePlugins{Device: x.deviceName(), Online: true, Plugins: own}
	if err != nil {
		here.Problem = err.Error()
	}
	all.Devices = append(all.Devices, here)
	node, err := x.node()
	if err != nil {
		return all
	}
	peers, _ := node.Peers(ctx)
	listed := make([]devicePlugins, len(peers))
	var wg sync.WaitGroup
	for i, peer := range peers {
		listed[i] = devicePlugins{Device: peer.Name, Online: peer.Online, Plugins: []plugins.Plugin{}}
		if peer.Online {
			wg.Go(func() { listed[i].list(ctx, node) })
		}
	}
	wg.Wait()
	all.Devices = append(all.Devices, listed...)
	return all
}

func (d *devicePlugins) list(ctx context.Context, node *network.Node) {
	ctx, cancel := context.WithTimeout(ctx, listWait)
	defer cancel()
	if err := node.Call(ctx, d.Device, "GET", "/plugins", nil, &d.Plugins); err != nil {
		// A list half read, as from a device on another version, isn't shown.
		d.Plugins = []plugins.Plugin{}
		d.Problem = (&words.Word{Key: "plugins.not_listed", Args: words.Args{"device": d.Device}}).Error()
	}
}

// pausePlugins turns Pause all to pause here, and tells the other devices
// through this device's state, so one away now follows when it is back.
func (x *Xenon) pausePlugins(pause plugins.Pause) error {
	took, err := x.plugins.SetPaused(pause)
	if took {
		x.setState(func(s *network.State) { s.PluginsPaused, s.PluginsPausedAt = pause.On, pause.At })
	}
	return err
}

// followPause takes the latest Pause all any device tells.
func (x *Xenon) followPause(peers []network.Peer) {
	for _, peer := range peers {
		if at := peer.State.PluginsPausedAt; at.After(x.plugins.Paused().At) {
			x.pausePlugins(plugins.Pause{On: peer.State.PluginsPaused, At: at})
		}
	}
}

// sendSignal hands s to device's plugins: here when device is this one, and
// otherwise through its route, which names this device as the sender.
func (x *Xenon) sendSignal(ctx context.Context, device string, s plugins.Signal) error {
	node, err := x.node()
	if device == "" || err == nil && device == node.Name {
		s.From = x.deviceName()
		return x.plugins.Hear(ctx, s)
	}
	if err != nil {
		return err
	}
	return node.Call(ctx, device, "POST", "/plugins/signal", s, nil)
}

// hearPresence tells the plugins which of the person's devices came or
// went since the peers were last told; the first list is how things are,
// not a change.
func (x *Xenon) hearPresence(peers []network.Peer) {
	online := map[string]bool{}
	for _, peer := range peers {
		online[peer.Name] = peer.Online
	}
	was := x.online
	x.online = online
	if was == nil {
		return
	}
	for device, on := range online {
		if on != was[device] {
			state := map[bool]string{true: "came", false: "went"}[on]
			x.plugins.Heard(x.ctx, plugins.Event{"kind": "presence", "state": state, "name": device})
		}
	}
}
