// Package tools holds the tools the model can call, and the MCP server that
// serves them.
//
// Each tool is described in catalogue/<size>/<name>.jsonc (JSON with
// comments), so its words read the same on every platform, and lists the
// platforms it runs on. Go runs its own tools; the app runs the rest, once it
// has them.
package tools

import (
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tailscale/hujson"

	"github.com/heyxenon/xenon/libxenon/files"
	"github.com/heyxenon/xenon/libxenon/internal/wait"
	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/permissions"
	"github.com/heyxenon/xenon/libxenon/plugins"
)

//go:embed catalogue/*/*.jsonc
var jsonc embed.FS

// Size says which models get a tool, by their context window. A tool's folder
// in catalogue/ names its size.
type Size string

const (
	Essential Size = "essential" // every model gets these
	Standard  Size = "standard"  // all but the smallest models
	Extended  Size = "extended"  // only models with room for every tool
)

type entry struct {
	mcp.Tool
	Descriptions map[network.Platform]string `json:"descriptions"` // where a platform's words differ
	Platforms    []network.Platform          `json:"platforms"`
	WaitSeconds  int                         `json:"waitSeconds"` // how long Go waits for the app's answer, if not a minute
	Size         Size                        `json:"-"`
}

var catalogue = load()

// entryNamed finds a tool in the catalogue.
func entryNamed(name string) (entry, bool) {
	i := slices.IndexFunc(catalogue, func(e entry) bool { return e.Name == name })
	if i < 0 {
		return entry{}, false
	}
	return catalogue[i], true
}

func load() []entry {
	names, err := fs.Glob(jsonc, "catalogue/*/*.jsonc")
	if err != nil {
		panic(err)
	}
	list := make([]entry, len(names))
	for i, name := range names {
		raw, err := jsonc.ReadFile(name)
		if err != nil {
			panic(err)
		}
		if raw, err = hujson.Standardize(raw); err != nil {
			panic(fmt.Sprintf("%s: %v", name, err))
		}
		if err := json.Unmarshal(raw, &list[i]); err != nil {
			panic(fmt.Sprintf("%s: %v", name, err))
		}
		list[i].Name = strings.TrimSuffix(path.Base(name), ".jsonc")
		list[i].Size = Size(path.Base(path.Dir(name)))
		if !slices.Contains([]Size{Essential, Standard, Extended}, list[i].Size) {
			panic(fmt.Sprintf("%s: no size named %q", name, list[i].Size))
		}
	}
	return list
}

// Device is the device the tools run on.
type Device struct {
	Platform network.Platform
	AppTools []string // the tools its app runs
	RunOnApp func(ctx context.Context, name string, args map[string]any) (map[string]any, error)
	SelfName func() (string, error)                        // its name in the network, once it has joined
	Peers    func(context.Context) ([]network.Peer, error) // the other devices in the network
	Reach    func(device string) mcp.Transport             // connects to a device's tools, this one's too
	Files    string                                        // its xenon folder, where files sent to it arrive
	Skills   string                                        // keeps <app>/<skill>/SKILL.md, what xenon learned about apps
	Plugins  *plugins.Plugins                              // the programs xenon wrote to run on a schedule

	// Allow asks the app's gate for an access, e.g. "files".
	Allow func(ctx context.Context, access string) error
	// Need asks the person for the accesses an app's tool lacks, e.g. "your
	// calendar", and returns nil once they're allowed.
	Need func(ctx context.Context, accesses []string) error
	// Ask asks the person question, which yes answers, such as Remove.
	Ask func(ctx context.Context, question, yes *words.Word) (bool, error)

	Screens   Screens
	Bluetooth Bluetooth
}

// Server serves the tools that run on d's platform: Go's own, and those its
// app runs. Go tools return any, so go-sdk derives no output schema for them.
func Server(d Device) (*Tools, error) {
	for _, name := range d.AppTools {
		if !slices.ContainsFunc(catalogue, func(e entry) bool { return e.Name == name }) {
			return nil, fmt.Errorf("no tool named %q", name)
		}
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "xenon"}, nil)
	s.AddReceivingMiddleware(plainArguments, unlisted, logged)
	folder := files.Folder{Dir: d.Files, Allow: d.Allow, Open: d.open}
	mcp.AddTool(s, files.ReceiveTool, folder.Receive)
	goTools := d.goTools(folder)
	for _, e := range catalogue {
		if !slices.Contains(e.Platforms, d.Platform) {
			continue
		}
		t := e.Tool
		t.Description = cmp.Or(e.Descriptions[d.Platform], t.Description)
		if add, ok := goTools[t.Name]; ok {
			add(s, &t)
		} else if slices.Contains(d.AppTools, t.Name) {
			mcp.AddTool(s, &t, func(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
				return d.appToolResult(ctx, t.Name, args)
			})
		}
	}
	return &Tools{server: s}, nil
}

// goTools are the tools Go runs, by name, each ready to add to a server.
func (d Device) goTools(folder files.Folder) map[string]func(*mcp.Server, *mcp.Tool) {
	return map[string]func(*mcp.Server, *mcp.Tool){
		"devices":          add(d.devices),
		"use_device":       add(d.useDevice),
		"list_files":       add(folder.List),
		"send_files":       add(folder.Send),
		"list_skills":      add(d.listSkills),
		"read_skill":       add(d.readSkill),
		"write_skill":      add(d.writeSkill),
		"delete_skill":     add(d.deleteSkill),
		"write_plugin":     add(d.writePlugin),
		"list_plugins":     add(d.listPlugins),
		"remove_plugin":    add(d.removePlugin),
		"notify":           add(d.notify),
		"signal":           add(d.signal),
		"list_triggers":    add(d.listTriggers),
		"share_screen":     add(d.shareScreen),
		"bluetooth_status": add(d.bluetoothStatus),
		"bluetooth_tap":    add(d.bluetoothTap),
		"bluetooth_swipe":  add(d.bluetoothSwipe),
		"bluetooth_type":   add(d.bluetoothType),
		"bluetooth_key":    add(d.bluetoothKey),
	}
}

// add adds a tool with handler h to a server.
func add[In, Out any](h mcp.ToolHandlerFor[In, Out]) func(*mcp.Server, *mcp.Tool) {
	return func(s *mcp.Server, t *mcp.Tool) { mcp.AddTool(s, t, h) }
}

// appToolResult runs one of the app's tools. Its result may carry a picture,
// {"type": "image/jpeg", "data": "<base64>"}, which goes back as an image,
// with the rest of the result as text.
func (d Device) appToolResult(ctx context.Context, name string, args map[string]any) (*mcp.CallToolResult, any, error) {
	got, err := d.runAppTool(ctx, name, args)
	if needs := permissions.Lacking(err); needs != nil {
		if err := d.Need(ctx, needs); err != nil {
			return nil, nil, err
		}
		got, err = d.runAppTool(ctx, name, args)
	}
	if err != nil {
		return nil, nil, err
	}
	if got["picture"] == nil {
		return nil, got, nil
	}
	var picture struct {
		Type string `json:"type"`
		Data []byte `json:"data"`
	}
	// Round-trip through JSON so the base64 "data" decodes into bytes.
	raw, err := json.Marshal(got["picture"])
	if err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal(raw, &picture); err != nil {
		return nil, nil, err
	}
	delete(got, "picture")
	return withPicture(got, &mcp.ImageContent{MIMEType: picture.Type, Data: picture.Data})
}

// runAppTool runs one of the app's tools once, within its wait.
func (d Device) runAppTool(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, appWait(name))
	defer cancel()
	got, err := d.RunOnApp(ctx, name, args)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, wait.ErrWaiting
	}
	return got, err
}

// pictured is a Go tool's result, with picture, a JPEG, as an image when
// there is one.
func pictured(result any, picture []byte) (*mcp.CallToolResult, any, error) {
	if picture == nil {
		return nil, result, nil
	}
	return withPicture(result, &mcp.ImageContent{MIMEType: "image/jpeg", Data: picture})
}

// withPicture is result as text, then picture: one shape for every tool that
// shows a screen.
func withPicture(result any, picture *mcp.ImageContent) (*mcp.CallToolResult, any, error) {
	text, err := json.Marshal(result)
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(text)}, picture}}, nil, nil
}

// unlisted keeps files.ReceiveTool out of every tool list, so no model is
// offered it; devices still call it by name.
func unlisted(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if list, ok := res.(*mcp.ListToolsResult); ok {
			list.Tools = slices.DeleteFunc(list.Tools, func(t *mcp.Tool) bool { return t.Name == files.ReceiveTool.Name })
		}
		return res, err
	}
}

// logged logs each tool call, how long it took and how it ended, so a run
// can be read back from the app's log.
func logged(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		call, ok := req.(*mcp.CallToolRequest)
		if !ok {
			return next(ctx, method, req)
		}
		start := time.Now()
		res, err := next(ctx, method, req)
		took := time.Since(start).Round(time.Millisecond)
		switch result, _ := res.(*mcp.CallToolResult); {
		case err != nil:
			log.Printf("tool %s: %v (%s)", call.Params.Name, err, took)
		case result != nil && result.IsError:
			log.Printf("tool %s: %s (%s)", call.Params.Name, firstText(result), took)
		default:
			log.Printf("tool %s: done (%s)", call.Params.Name, took)
		}
		return res, err
	}
}

// Names lists the tools of the given sizes.
func Names(sizes ...Size) []string {
	var names []string
	for _, e := range catalogue {
		if slices.Contains(sizes, e.Size) {
			names = append(names, e.Name)
		}
	}
	return names
}
