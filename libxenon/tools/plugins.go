package tools

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon/libxenon/internal/plugins"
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

// removePlugin removes a plugin, as the Plugins page does.
func (d Device) removePlugin(_ context.Context, _ *mcp.CallToolRequest, in pluginName) (*mcp.CallToolResult, any, error) {
	if err := d.Plugins.Remove(in.Name); err != nil {
		return nil, nil, err
	}
	return said("Removed the plugin %s.", in.Name), nil, nil
}
