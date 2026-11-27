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
	"path"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tailscale/hujson"

	"github.com/heyxenon/xenon/libxenon/files"
	"github.com/heyxenon/xenon/libxenon/internal/wait"
	"github.com/heyxenon/xenon/libxenon/network"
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

	// Allow asks the app's gate for an access, e.g. "files".
	Allow func(ctx context.Context, access string) error

	Screens   Screens
	Bluetooth Bluetooth
}

// Server serves the tools that run on d's platform: Go's own, and those its
// app runs. Go tools return any, so go-sdk derives no output schema for them.
func Server(d Device) (*mcp.Server, error) {
	for _, name := range d.AppTools {
		if !slices.ContainsFunc(catalogue, func(e entry) bool { return e.Name == name }) {
			return nil, fmt.Errorf("no tool named %q", name)
		}
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "xenon"}, nil)
	s.AddReceivingMiddleware(plainArguments, unlisted)
	folder := files.Folder{Dir: d.Files, Allow: d.Allow, Open: d.open}
	mcp.AddTool(s, files.ReceiveTool, folder.Receive)
	for _, e := range catalogue {
		if !slices.Contains(e.Platforms, d.Platform) {
			continue
		}
		t := e.Tool
		t.Description = cmp.Or(e.Descriptions[d.Platform], t.Description)
		switch t.Name {
		case "devices":
			mcp.AddTool(s, &t, d.devices)
		case "use_device":
			mcp.AddTool(s, &t, d.useDevice)
		case "list_files":
			mcp.AddTool(s, &t, folder.List)
		case "send_files":
			mcp.AddTool(s, &t, folder.Send)
		case "list_skills":
			mcp.AddTool(s, &t, d.listSkills)
		case "read_skill":
			mcp.AddTool(s, &t, d.readSkill)
		case "write_skill":
			mcp.AddTool(s, &t, d.writeSkill)
		case "delete_skill":
			mcp.AddTool(s, &t, d.deleteSkill)
		case "share_screen":
			mcp.AddTool(s, &t, d.shareScreen)
		case "bluetooth_pair":
			mcp.AddTool(s, &t, d.bluetoothPair)
		case "bluetooth_forget":
			mcp.AddTool(s, &t, d.bluetoothForget)
		case "bluetooth_status":
			mcp.AddTool(s, &t, d.bluetoothStatus)
		case "bluetooth_tap":
			mcp.AddTool(s, &t, d.bluetoothTap)
		case "bluetooth_swipe":
			mcp.AddTool(s, &t, d.bluetoothSwipe)
		case "bluetooth_type":
			mcp.AddTool(s, &t, d.bluetoothType)
		case "bluetooth_key":
			mcp.AddTool(s, &t, d.bluetoothKey)
		default:
			if slices.Contains(d.AppTools, t.Name) {
				mcp.AddTool(s, &t, func(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
					return d.appToolResult(ctx, t.Name, args)
				})
			}
		}
	}
	return s, nil
}

// appToolResult runs one of the app's tools. Its result may carry a picture,
// {"type": "image/jpeg", "data": "<base64>"}, which goes back as an image,
// with the rest of the result as text.
func (d Device) appToolResult(ctx context.Context, name string, args map[string]any) (*mcp.CallToolResult, any, error) {
	ctx, cancel := context.WithTimeout(ctx, appWait(name))
	defer cancel()
	got, err := d.RunOnApp(ctx, name, args)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, nil, wait.ErrWaiting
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
	text, err := json.Marshal(got)
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.TextContent{Text: string(text)},
		&mcp.ImageContent{MIMEType: picture.Type, Data: picture.Data},
	}}, nil, nil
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
