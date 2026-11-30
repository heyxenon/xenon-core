package bind

import (
	"context"

	"github.com/heyxenon/xenon/libxenon/plugins"
)

// pluginCall is the plugins call named name, or nil if there's none.
func pluginCall(ctx context.Context, name string, p *plugins.Plugins) func(args string) (string, error) {
	switch name {
	case "plugins": // {}; gives [Plugin], by title, as plugins/README.md says
		return answering(func(struct{}) ([]plugins.Plugin, error) { return p.List() })
	case "plugin.on": // e.g. {"name":"evening-ring","on":true}
		return with(func(a struct {
			Name string
			On   bool
		}) error {
			return p.SetOn(a.Name, a.On)
		})
	case "plugin.run": // e.g. {"name":"evening-ring"}
		return with(func(a struct{ Name string }) error { return p.RunNow(ctx, a.Name) })
	case "plugin.remove": // e.g. {"name":"evening-ring"}
		return with(func(a struct{ Name string }) error { return p.Remove(a.Name) })
	case "plugin.answer": // e.g. {"plugin":"drink-water","notice":"…","button":"Done"}
		return with(func(a plugins.Answer) error { return p.Answer(ctx, a) })
	case "plugin.event": // e.g. {"kind":"screen","state":"locked"}
		return with(func(e plugins.Event) error { return p.Heard(ctx, e) })
	}
	return nil
}

// callPeer calls a route on another device of the network.
func (x *Xenon) callPeer(ctx context.Context, device, method, path string, in, out any) error {
	node, err := x.node()
	if err != nil {
		return err
	}
	return node.Call(ctx, device, method, path, in, out)
}
