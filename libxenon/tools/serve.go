// Package tools holds the tools the model can call, and serves them over MCP.
//
// Each tool is described in <name>.jsonc (JSON with comments), so its words
// read the same on every platform.
package tools

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tailscale/hujson"

	"github.com/heyxenon/xenon/libxenon/network"
)

//go:embed *.jsonc
var files embed.FS

var catalogue = load()

func load() []mcp.Tool {
	names, err := fs.Glob(files, "*.jsonc")
	if err != nil {
		panic(err)
	}
	list := make([]mcp.Tool, len(names))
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

// Server serves the tools, which Go runs.
func Server(peers func(context.Context) ([]network.Peer, error)) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "xenon"}, nil)
	for _, t := range catalogue {
		if t.Name == "devices" {
			mcp.AddTool(s, &t, devices(peers))
		}
	}
	return s
}
