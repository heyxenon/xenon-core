package tools

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/plugins"
)

type pluginList struct {
	Plugins []plugins.Plugin `json:"plugins"`
}

type pluginName struct {
	Name string `json:"name"`
}

// writePlugin keeps a plugin, off until the person turns it on. An iPhone
// runs xenon only while it is open, so a plugin that only keeps a schedule,
// written there, goes to a device that keeps time, if one is online.
func (d Device) writePlugin(ctx context.Context, _ *mcp.CallToolRequest, in plugins.Text) (*mcp.CallToolResult, any, error) {
	if in.OnlySchedules() {
		if keeper := d.timeKeeper(ctx); keeper != "" {
			return d.writeOn(ctx, keeper, in)
		}
	}
	if err := d.Plugins.Write(in); err != nil {
		return nil, nil, err
	}
	return said("Wrote the plugin %s. It is off until the person turns it on in Plugins.", in.Title), nil, nil
}

// timeKeeper is the device an iPhone's schedules run on: an Android phone
// online, or else a computer, or "" on any other device or with none online.
func (d Device) timeKeeper(ctx context.Context) string {
	if d.Platform != network.IOS {
		return ""
	}
	peers, err := d.Peers(ctx)
	if err != nil {
		return ""
	}
	keeper, best := "", 0
	for _, p := range peers {
		if rank := keepsTime(p.State.Platform); p.Online && rank > best {
			keeper, best = p.Name, rank
		}
	}
	return keeper
}

// keepsTime ranks how well a platform keeps a schedule: an Android phone,
// always with the person, before a computer, and 0 for one that can't.
func keepsTime(platform network.Platform) int {
	switch platform {
	case network.Android:
		return 2
	case network.MacOS, network.Windows, network.Linux:
		return 1
	}
	return 0
}

// writeOn writes a plugin on keeper with its own write_plugin, and removes
// a copy of it kept here, which would run as well.
func (d Device) writeOn(ctx context.Context, keeper string, in plugins.Text) (*mcp.CallToolResult, any, error) {
	session, err := d.open(ctx, keeper)
	if err != nil {
		return nil, nil, err
	}
	defer session.Close()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "write_plugin", Arguments: in})
	if err != nil || result.IsError {
		return result, nil, err
	}
	if _, err := d.Plugins.Get(in.Name); err == nil {
		if err := d.Plugins.Remove(in.Name); err != nil {
			return nil, nil, err
		}
	}
	return said("This iPhone runs plugins only while xenon is open, so %s is on %s, which keeps time; it uses %s's tools, and reaches this iPhone's through use_device. It is off until the person turns it on in Plugins.", in.Title, keeper, keeper), nil, nil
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
func (d Device) notify(ctx context.Context, _ *mcp.CallToolRequest, in plugins.Notice) (*mcp.CallToolResult, any, error) {
	posted, err := d.Plugins.Notify(ctx, "", in)
	if err != nil {
		return nil, nil, err
	}
	return nil, posted, nil
}

type signalArgs struct {
	Name   string `json:"name"`
	Device string `json:"device,omitempty"`
	Text   string `json:"text,omitempty"`
}

// signal sends a signal for the model. A plugin's own call is answered
// before it gets here, with its place in a chain.
func (d Device) signal(ctx context.Context, _ *mcp.CallToolRequest, in signalArgs) (*mcp.CallToolResult, any, error) {
	if err := d.Plugins.SendSignal(ctx, in.Device, plugins.Signal{Name: in.Name, Text: in.Text}); err != nil {
		return nil, nil, err
	}
	return said("Sent the signal %s.", in.Name), nil, nil
}

type triggerList struct {
	Devices []deviceTriggers `json:"devices"`
}

type deviceTriggers struct {
	Device   string   `json:"device"`
	Online   bool     `json:"online"`
	Triggers []string `json:"triggers"` // what sets plugins off there, besides at
	Tools    []string `json:"tools,omitempty"`
	Problem  string   `json:"problem,omitempty"` // a Word, as JSON
}

// listTriggers lists what sets plugins off on each device and the tools it
// has, this one first.
func (d Device) listTriggers(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	self, err := d.SelfName()
	if err != nil {
		return nil, nil, err
	}
	peers, err := d.Peers(ctx)
	if err != nil {
		return nil, nil, err
	}
	list := triggerList{Devices: []deviceTriggers{{Device: self, Online: true, Triggers: plugins.Hearable(d.Plugins.Hears)}}}
	for _, p := range peers {
		list.Devices = append(list.Devices, deviceTriggers{Device: p.Name, Online: p.Online, Triggers: plugins.Hearable(p.State.Hears)})
	}
	network.AskEach(ctx, len(list.Devices), func(ctx context.Context, i int) {
		if list.Devices[i].Online {
			d.listTools(ctx, &list.Devices[i])
		}
	})
	return nil, list, nil
}

// listTools fills in the tools a device has, or why it didn't say.
func (d Device) listTools(ctx context.Context, device *deviceTriggers) {
	session, err := d.open(ctx, device.Device)
	if err == nil {
		defer session.Close()
		var list toolList
		if list, err = toolsOf(ctx, session); err == nil {
			for _, t := range list.Tools {
				device.Tools = append(device.Tools, t.Name)
			}
			return
		}
	}
	device.Problem = (&words.Word{Key: "plugins.tools_not_listed", Args: words.Args{"device": device.Device}}).Error()
}
