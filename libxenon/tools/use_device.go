package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// The schema is in catalogue/essential/use_device.jsonc.
type useDeviceArgs struct {
	Device    string         `json:"device"`
	Tool      string         `json:"tool,omitempty"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

type toolList struct {
	Tools []*mcp.Tool `json:"tools"`
}

// Brief is the key a model with a small context window sets in a tool call's
// _meta, so a list of another device's tools fits its window.
const Brief = "xenon/brief"

type briefList struct {
	Tools []briefTool `json:"tools"`
}

type briefTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// brief keeps each tool's name and the first sentence of its description; a
// call with wrong arguments is told what the tool takes.
func (l toolList) brief() briefList {
	var short briefList
	for _, t := range l.Tools {
		short.Tools = append(short.Tools, briefTool{t.Name, firstSentence(t.Description)})
	}
	return short
}

func firstSentence(s string) string {
	end := len(s)
	for _, stop := range []string{". ", ": ", "; "} {
		if i := strings.Index(s, stop); i >= 0 && i+1 < end {
			end = i + 1
		}
	}
	return s[:end]
}

// useDevice lists a device's tools, or runs one, through that device's own
// server; this device's own tools too.
func (d Device) useDevice(ctx context.Context, req *mcp.CallToolRequest, in useDeviceArgs) (*mcp.CallToolResult, any, error) {
	session, err := d.open(ctx, in.Device)
	if err != nil {
		return nil, nil, err
	}
	defer session.Close()
	if in.Tool == "" {
		list, err := toolsOf(ctx, session)
		if err == nil && req.Params.GetMeta()[Brief] == true {
			return nil, list.brief(), nil
		}
		return nil, list, err
	}
	result, err := callTool(ctx, session, in)
	return result, nil, err
}

// callTool runs one of a device's tools. MCP fails a tool the device doesn't
// have with an error about the transport, so that one gets a sentence.
func callTool(ctx context.Context, session *mcp.ClientSession, in useDeviceArgs) (*mcp.CallToolResult, error) {
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: in.Tool, Arguments: in.Arguments})
	if err == nil {
		return result, nil
	}
	list, listErr := toolsOf(ctx, session)
	if listErr == nil && !slices.ContainsFunc(list.Tools, func(t *mcp.Tool) bool { return t.Name == in.Tool }) {
		return nil, fmt.Errorf("%s has no tool called %s.", in.Device, in.Tool)
	}
	return nil, err
}

// open connects to a device's tools.
func (d Device) open(ctx context.Context, name string) (*mcp.ClientSession, error) {
	if err := d.online(ctx, name); err != nil {
		return nil, err
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "xenon"}, nil).Connect(ctx, d.Reach(name), nil)
	if refused := (*words.Word)(nil); errors.As(err, &refused) {
		return nil, refused
	}
	if err != nil {
		return nil, fmt.Errorf("%s didn't answer; xenon may not be running there.", name)
	}
	return session, nil
}

// online checks that a device is on the network now, so a device that's away
// fails at once, not when the connection times out. This device always is.
func (d Device) online(ctx context.Context, name string) error {
	self, err := d.SelfName()
	if err != nil {
		return err
	}
	if name == self {
		return nil
	}
	peers, err := d.Peers(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(peers, func(p network.Peer) bool { return p.Name == name })
	switch {
	case i < 0:
		return fmt.Errorf("There is no device called %s.", name)
	case !peers[i].Online:
		return fmt.Errorf("%s is offline.", name)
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
