// Package tools holds the tools the model can call, and serves them over MCP.
//
// Each tool is described in <name>.jsonc (JSON with comments), so its words
// read the same on every platform, and lists the platforms it runs on. Go runs
// its own tools; the app runs the rest, once it has them.
package tools

import (
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tailscale/hujson"

	"github.com/heyxenon/xenon/libxenon/network"
)

//go:embed *.jsonc
var files embed.FS

type entry struct {
	mcp.Tool
	Descriptions map[network.Platform]string `json:"descriptions"` // where a platform's words differ
	Platforms    []network.Platform          `json:"platforms"`
	Small        bool                        `json:"small"` // also offered to small models
}

var catalogue = load()

func load() []entry {
	names, err := fs.Glob(files, "*.jsonc")
	if err != nil {
		panic(err)
	}
	list := make([]entry, len(names))
	for i, name := range names {
		raw, err := files.ReadFile(name)
		if err != nil {
			panic(err)
		}
		if raw, err = hujson.Standardize(raw); err != nil {
			panic(fmt.Sprintf("%s: %v", name, err))
		}
		if err := json.Unmarshal(raw, &list[i]); err != nil {
			panic(fmt.Sprintf("%s: %v", name, err))
		}
		list[i].Name = strings.TrimSuffix(name, ".jsonc")
	}
	return list
}

// Device is the device the tools run on.
type Device struct {
	Platform network.Platform
	AppTools []string // the tools its app runs
	RunOnApp func(ctx context.Context, name string, args map[string]any) (map[string]any, error)
	Peers    func(context.Context) ([]network.Peer, error) // the other devices in the network
	Reach    func(device string) mcp.Transport             // connects to another device's tools
}

// Server serves the tools that run on d's platform: Go's own, and those its
// app runs.
func Server(d Device) (*mcp.Server, error) {
	for _, name := range d.AppTools {
		if !slices.ContainsFunc(catalogue, func(e entry) bool { return e.Name == name }) {
			return nil, fmt.Errorf("no tool named %q", name)
		}
	}
	inGo := map[string]func(*mcp.Server, *mcp.Tool){
		"devices":    func(s *mcp.Server, t *mcp.Tool) { mcp.AddTool(s, t, d.devices) },
		"use_device": func(s *mcp.Server, t *mcp.Tool) { mcp.AddTool(s, t, d.useDevice) },
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "xenon"}, nil)
	for _, e := range catalogue {
		if !slices.Contains(e.Platforms, d.Platform) {
			continue
		}
		t := e.Tool
		t.Description = cmp.Or(e.Descriptions[d.Platform], t.Description)
		if add, ok := inGo[t.Name]; ok {
			add(s, &t)
		} else if slices.Contains(d.AppTools, t.Name) {
			mcp.AddTool(s, &t, func(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
				got, err := d.RunOnApp(ctx, t.Name, args)
				return nil, got, err
			})
		}
	}
	return s, nil
}

// Small names the tools small models get.
func Small() []string {
	var names []string
	for _, e := range catalogue {
		if e.Small {
			names = append(names, e.Name)
		}
	}
	return names
}
