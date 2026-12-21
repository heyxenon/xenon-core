package bind

import (
	"context"
	"encoding/json"
	"net/url"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/plugins"
)

// pluginsKind is the message a device sends the ones it is linked to when
// its plugins change, so their Plugins pages list them again.
const pluginsKind = "plugins"

// tellPlugins tells the app of an event of the plugins, and, when the
// plugins changed, every linked device, whose page lists this device's.
func (x *Xenon) tellPlugins(topic string, v any) {
	x.send(topic, v)
	if topic != "plugins" {
		return
	}
	if node, err := x.node(); err == nil {
		_ = node.SendAll(pluginsKind, struct{}{})
	}
}

// postNotice has the app show n, which it answers {"posted": false} when
// the system wouldn't show it, so the caller learns how to turn notices on.
func (x *Xenon) postNotice(ctx context.Context, n plugins.Notice) error {
	var args map[string]any
	data, _ := json.Marshal(n)
	_ = json.Unmarshal(data, &args)
	shown, err := x.runOnApp(ctx, "notify", args)
	if err != nil {
		return err
	}
	if shown["posted"] != true {
		return &words.Word{Key: "tools.notifications_off_" + string(x.platform)}
	}
	return nil
}

// pluginsChangedElsewhere tells the app that another device's plugins
// changed. It doesn't tell the other devices in turn.
func (x *Xenon) pluginsChangedElsewhere(string, json.RawMessage) {
	if list, err := x.plugins.List(); err == nil {
		x.send("plugins", list)
	}
}

// pluginCall is the plugins call named name, or nil if there's none. A call
// with a device acts on that device's plugins, through its routes.
func (x *Xenon) pluginCall(name string) func(args string) (string, error) {
	p, ctx := x.plugins, x.ctx
	switch name {
	case "plugins": // {}; gives [Plugin], by title, as plugins/README.md says
		return answering(func(struct{}) ([]plugins.Plugin, error) { return p.List() })
	case "plugins.everywhere": // {}; gives Everywhere
		return answering(func(struct{}) (everywhere, error) { return x.everywhere(ctx) })
	case "plugins.pause": // e.g. {"on":true}, on every device
		return with(func(a struct{ On bool }) error { return x.pausePlugins(plugins.Pause{On: a.On, At: time.Now()}) })
	case "plugin.on": // e.g. {"device":"mac","name":"evening-ring","on":true,"reviewed":"<its review, from the list the app showed>"}
		return with(func(a pluginArgs) error {
			if p.IsHere(a.Device) && a.On {
				return p.TurnOnReviewed(a.Name, a.Reviewed)
			}
			if p.IsHere(a.Device) {
				return p.SetOn(a.Name, false)
			}
			return x.changeOn(a.Device, "PUT", a.path("/on"), a.On)
		})
	case "plugin.run": // e.g. {"device":"mac","name":"evening-ring"}
		return with(func(a pluginArgs) error {
			if p.IsHere(a.Device) {
				return p.RunNow(ctx, a.Name)
			}
			return x.callPeer(ctx, a.Device, "POST", a.path("/run"), nil, nil)
		})
	case "plugin.remove": // e.g. {"device":"mac","name":"evening-ring"}
		return with(func(a pluginArgs) error {
			if p.IsHere(a.Device) {
				return p.Remove(a.Name)
			}
			return x.changeOn(a.Device, "DELETE", a.path(""), nil)
		})
	case "plugin.runs": // e.g. {"device":"mac","name":"evening-ring"}; gives [Ran], newest first
		return answering(func(a pluginArgs) ([]plugins.Ran, error) {
			if p.IsHere(a.Device) {
				return p.Runs(a.Name)
			}
			var runs []plugins.Ran
			err := x.callPeer(ctx, a.Device, "GET", a.path("/runs"), nil, &runs)
			return runs, err
		})
	case "plugin.answer": // e.g. {"plugin":"drink-water","button":"Done"}
		return with(func(a plugins.Answer) error { return p.Answer(ctx, a) })
	case "plugin.signal": // e.g. {"name":"leaving-home","text":"…","from":"shortcut"}, from this device
		return with(func(a signalArgs) error { return p.Hear(ctx, plugins.Signal{Name: a.Name, Text: a.Text, From: a.From}) })
	case "plugins.due": // {}; the app's alarm woke Go for the next schedule, as plugins.next said
		return with(func(struct{}) error { p.Due(ctx); return nil })
	case "plugin.event": // e.g. {"kind":"screen","state":"locked"}
		return with(func(e plugins.Event) error { return p.Heard(ctx, e) })
	}
	return nil
}

type pluginArgs struct {
	Device   string // "" or this device's name for this one
	Name     string
	On       bool
	Reviewed string // the plugin's review, as listed when the person saw it before turning it on
}

// signalArgs is a signal from something on this device: shortcut, app, an
// app's package or command_line, as From says.
type signalArgs struct {
	Name, Text, From string
}

func (a pluginArgs) path(rest string) string { return "/plugins/" + url.PathEscape(a.Name) + rest }

// changeOn changes a plugin on another device through its route, then
// tells the app, which hears of changes only from its own device.
func (x *Xenon) changeOn(device, method, path string, in any) error {
	if err := x.callPeer(x.ctx, device, method, path, in, nil); err != nil {
		return err
	}
	x.plugins.Changed()
	return nil
}

// everywhere is every device's plugins, for the person's one Plugins page.
type everywhere struct {
	Paused  bool            `json:"paused"`
	Devices []devicePlugins `json:"devices"`           // this device first
	Problem string          `json:"problem,omitempty"` // a Word, as JSON, when the other devices couldn't be listed
}

type devicePlugins struct {
	Device  string           `json:"device"`
	Online  bool             `json:"online"`
	Plugins []plugins.Plugin `json:"plugins"`           // none when it could not be listed
	Problem string           `json:"problem,omitempty"` // a Word, as JSON
}

func (x *Xenon) everywhere(ctx context.Context) (everywhere, error) {
	all := everywhere{Paused: x.plugins.Paused().On}
	own, err := x.plugins.List()
	here := devicePlugins{Device: x.deviceName(), Online: true, Plugins: own}
	if err != nil {
		here.Plugins = []plugins.Plugin{}
		here.Problem = (&words.Word{Key: "plugins.unreadable", Args: words.Args{"device": here.Device}}).Error()
	}
	all.Devices = append(all.Devices, here)
	node, err := x.node()
	if err != nil {
		return all, nil // off the network, this device is all there is
	}
	peers, err := node.Peers(ctx)
	if err != nil {
		all.Problem = (&words.Word{Key: "plugins.others_unknown"}).Error()
		return all, nil
	}
	var listed []devicePlugins // a device that is away has no plugins to list, so it has no group
	for _, peer := range peers {
		if peer.Online {
			listed = append(listed, devicePlugins{Device: peer.Name, Online: true, Plugins: []plugins.Plugin{}})
		}
	}
	network.AskEach(ctx, len(listed), func(ctx context.Context, i int) { listed[i].list(ctx, node) })
	all.Devices = append(all.Devices, listed...)
	return all, nil
}

func (d *devicePlugins) list(ctx context.Context, node *network.Node) {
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
			_ = x.pausePlugins(plugins.Pause{On: peer.State.PluginsPaused, At: at})
		}
	}
}

// callPeer calls a route on another device of the network.
func (x *Xenon) callPeer(ctx context.Context, device, method, path string, in, out any) error {
	node, err := x.node()
	if err != nil {
		return err
	}
	return node.Call(ctx, device, method, path, in, out)
}

// heardPresence tells the plugins that device came or went.
func (x *Xenon) heardPresence(device string, came bool) {
	state := "went"
	if came {
		state = "came"
	}
	_ = x.plugins.Heard(x.ctx, plugins.Event{"kind": "presence", "state": state, "name": device})
}
