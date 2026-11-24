package tools

import (
	"context"
	"fmt"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon/libxenon/network"
)

type useDeviceArgs struct {
	Device    string         `json:"device" jsonschema:"The device's name, as devices lists it."`
	Tool      string         `json:"tool,omitempty" jsonschema:"One of its tools; leave it out to list them."`
	Arguments map[string]any `json:"arguments,omitempty" jsonschema:"That tool's arguments."`
}

type toolList struct {
	Tools []*mcp.Tool `json:"tools"`
}

// useDevice lists another device's tools, or runs one, through that device's
// own server.
func (d Device) useDevice(ctx context.Context, _ *mcp.CallToolRequest, in useDeviceArgs) (*mcp.CallToolResult, any, error) {
	session, err := d.open(ctx, in.Device)
	if err != nil {
		return nil, nil, err
	}
	defer session.Close()
	if in.Tool == "" {
		list, err := toolsOf(ctx, session)
		return nil, list, err
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: in.Tool, Arguments: in.Arguments})
	return result, nil, err
}

// open connects to another device's tools.
func (d Device) open(ctx context.Context, name string) (*mcp.ClientSession, error) {
	if err := d.online(ctx, name); err != nil {
		return nil, err
	}
	return mcp.NewClient(&mcp.Implementation{Name: "xenon"}, nil).Connect(ctx, d.Reach(name), nil)
}

// online checks that another device is on the network now, so a device
// that's away fails at once, not when the connection times out.
func (d Device) online(ctx context.Context, name string) error {
	peers, err := d.Peers(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(peers, func(p network.Peer) bool { return p.Name == name })
	switch {
	case i < 0:
		return fmt.Errorf("no device named %q", name)
	case !peers[i].Online:
		return fmt.Errorf("%s is offline", name)
	}
	return nil
}

// toolsOf lists a device's tools with what a model needs to call them.
func toolsOf(ctx context.Context, session *mcp.ClientSession) (toolList, error) {
	var list toolList
	for t, err := range session.Tools(ctx, nil) {
		if err != nil {
			return toolList{}, err
		}
		list.Tools = append(list.Tools, &mcp.Tool{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema})
	}
	return list, nil
}
