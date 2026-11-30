package tools

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/plugins"
)

type pluginList struct {
	Plugins []plugins.Plugin `json:"plugins"`
}

type pluginName struct {
	Name string `json:"name"`
}

// writePlugin keeps a plugin, off until the person turns it on.
func (d Device) writePlugin(_ context.Context, _ *mcp.CallToolRequest, in plugins.Text) (*mcp.CallToolResult, any, error) {
	if err := d.Plugins.Write(in); err != nil {
		return nil, nil, err
	}
	return said("Wrote the plugin %s. It is off until the person turns it on in Plugins.", in.Title), nil, nil
}

// listPlugins lists the plugins with their code, so one can be written again.
func (d Device) listPlugins(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
	list, err := d.Plugins.List()
	if err != nil {
		return nil, nil, err
	}
	return nil, pluginList{Plugins: list}, nil
}

// removePlugin removes a plugin once the person says yes, since the model
// may have been asked by anyone's words.
func (d Device) removePlugin(ctx context.Context, _ *mcp.CallToolRequest, in pluginName) (*mcp.CallToolResult, any, error) {
	plugin, err := d.Plugins.Get(in.Name)
	if err != nil {
		return nil, nil, err
	}
	yes, err := d.Ask(ctx, &words.Word{Key: "plugins.remove_ask", Args: words.Args{"title": plugin.Title}}, &words.Word{Key: "common.remove"})
	if err != nil {
		return nil, nil, err
	}
	if !yes {
		return said("The person said no, so %s stays.", plugin.Title), nil, nil
	}
	if err := d.Plugins.Remove(in.Name); err != nil {
		return nil, nil, err
	}
	return said("Removed the plugin %s.", plugin.Title), nil, nil
}

// notify posts a notice on this device. A plugin's own call is answered
// before it gets here, so this one is nobody's and its answers go nowhere.
func (d Device) notify(_ context.Context, _ *mcp.CallToolRequest, in plugins.Notice) (*mcp.CallToolResult, any, error) {
	posted, err := d.Plugins.Notify("", in)
	if err != nil {
		return nil, nil, err
	}
	return nil, posted, nil
}
