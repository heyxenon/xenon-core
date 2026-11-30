package bind

import (
	"github.com/heyxenon/xenon/libxenon/internal/plugins"
)

// pluginCall is the plugins call named name, or nil if there's none.
func pluginCall(name string, p *plugins.Plugins) func(args string) (string, error) {
	switch name {
	case "plugins": // {}; gives [{"name","title","about","when","tools","code","on","problem"?}], by title
		return answering(func(struct{}) ([]plugins.Plugin, error) { return p.List() })
	case "plugin.on": // e.g. {"name":"evening-ring","on":true}
		return with(func(a struct {
			Name string
			On   bool
		}) error {
			return p.SetOn(a.Name, a.On)
		})
	case "plugin.remove": // e.g. {"name":"evening-ring"}
		return with(func(a struct{ Name string }) error { return p.Remove(a.Name) })
	}
	return nil
}
