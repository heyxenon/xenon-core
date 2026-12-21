package bind

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"tailscale.com/tstest/integration/testcontrol"

	"github.com/heyxenon/xenon-core/libxenon/internal/nettest"
	"github.com/heyxenon/xenon-core/libxenon/internal/wait"
	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/plugins"
)

// The Mac uses the phone's tools over a network run inside the test: it
// lists them, then runs one in Go and two the phone's app answers, one with
// a picture. Named by its own name, the Mac uses its own tools.
func TestToolsOnAnotherDevice(t *testing.T) {
	control := nettest.Control(t)
	phone := join(t, control, device{Hostname: "phone", State: network.State{Platform: network.Android}, Tools: []string{"device_state", "screen"}})
	mac := join(t, control, device{Hostname: "mac", State: network.State{Platform: network.MacOS}})

	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), ownTools{mac}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	use := func(args map[string]any, v any) *mcp.CallToolResult {
		args["device"] = phone.net.Name
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "use_device", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		text := res.Content[0].(*mcp.TextContent).Text
		if err := json.Unmarshal([]byte(text), v); err != nil || res.IsError {
			t.Fatalf("%v gave %s", args, text)
		}
		return res
	}

	var listed struct{ Tools []mcp.Tool }
	use(map[string]any{}, &listed)
	names := make([]string, len(listed.Tools))
	for i, tl := range listed.Tools {
		names[i] = tl.Name
	}
	if !slices.Equal(names, []string{"bluetooth_key", "bluetooth_status", "bluetooth_swipe", "bluetooth_tap", "bluetooth_type", "delete_skill", "device_state", "devices", "list_files", "list_plugins", "list_skills", "list_triggers", "notify", "read_skill", "remove_plugin", "screen", "send_files", "share_screen", "signal", "use_device", "write_plugin", "write_skill"}) {
		t.Errorf("the phone lists %v", names)
	}
	if tl := listed.Tools[0]; tl.Description == "" || tl.InputSchema == nil {
		t.Errorf("%s comes without its description or schema", tl.Name)
	}

	var seen struct{ Devices []struct{ Name string } }
	use(map[string]any{"tool": "devices"}, &seen)
	if len(seen.Devices) != 1 || seen.Devices[0].Name != mac.net.Name {
		t.Errorf("the phone sees %+v", seen.Devices)
	}

	var state map[string]any
	use(map[string]any{"tool": "device_state"}, &state)
	if state["battery"] != 81.0 {
		t.Errorf("the phone's app said %v", state)
	}

	var screen map[string]any
	shown := use(map[string]any{"tool": "screen"}, &screen)
	if len(shown.Content) != 2 || screen["app"] != "Clock" || screen["picture"] != nil {
		t.Fatalf("the phone's screen came as %+v", shown.Content)
	}
	if picture, ok := shown.Content[1].(*mcp.ImageContent); !ok || picture.MIMEType != "image/jpeg" || !bytes.Equal(picture.Data, []byte{0xff, 0xd8, 0xff}) {
		t.Errorf("the phone's picture came as %+v", shown.Content[1])
	}

	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "use_device", Arguments: map[string]any{"device": "nowhere"}})
	if err != nil || !res.IsError || res.Content[0].(*mcp.TextContent).Text != "There is no device called nowhere." {
		t.Errorf("an unknown device gave %+v, %v", res, err)
	}

	res, err = session.CallTool(t.Context(), &mcp.CallToolParams{Name: "use_device", Arguments: map[string]any{"device": phone.net.Name, "tool": "fly"}})
	if err != nil || !res.IsError || res.Content[0].(*mcp.TextContent).Text != phone.net.Name+" has no tool called fly." {
		t.Errorf("an unknown tool gave %+v, %v", res, err)
	}

	res, err = session.CallTool(t.Context(), &mcp.CallToolParams{Name: "use_device", Arguments: map[string]any{"device": mac.net.Name, "tool": "devices"}})
	if err != nil || res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, phone.net.Name) {
		t.Errorf("the Mac using its own tools got %+v, %v", res, err)
	}
}

// A device that stops waiting for another device's app tool, as when its
// turn is stopped, has that device's app cancel the call.
func TestToolCancelOnAnotherDevice(t *testing.T) {
	control := nettest.Control(t)
	busy := &member{app: app{reply: func(string) string { <-t.Context().Done(); return `"result":{}` }}, control: control}
	phone := joinAs(t, device{Hostname: "phone", State: network.State{Platform: network.Android}, Tools: []string{"device_state"}}, busy)
	mac := join(t, control, device{Hostname: "mac", State: network.State{Platform: network.MacOS}})
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), ownTools{mac}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		heard(busy, "tool")
		cancel()
	}()
	args := map[string]any{"device": phone.net.Name, "tool": "device_state"}
	if _, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "use_device", Arguments: args}); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v; want the cancel", err)
	}
	if !heard(busy, "cancel_tool") {
		t.Fatal("the phone's app never heard cancel_tool")
	}
}

// heard waits up to five seconds for m to be told topic.
func heard(m *member, topic string) bool {
	for range 100 {
		if _, ok := m.told.Load(topic); ok {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// phoneApp answers screen with a picture, allows files, and answers every
// other tool with its battery. "/9j/" is base64 for FF D8 FF, the start of a JPEG.
func phoneApp(name string) string {
	switch name {
	case "screen":
		return `"result":{"app":"Clock","picture":{"type":"image/jpeg","data":"/9j/"}}`
	case "granted":
		return `"result":{"files":true}`
	}
	return `"result":{"battery":81}`
}

// member signs in on control as soon as it shows a link, and answers its
// app tools as app does.
type member struct {
	app
	control *testcontrol.Server
	told    sync.Map // the last body of each topic it was told
}

func (m *member) Event(topic, body string) {
	m.told.Store(topic, body)
	if topic == "link" {
		var shown struct{ Link string }
		_ = json.Unmarshal([]byte(body), &shown)
		m.control.CompleteAuth(shown.Link)
	}
	m.app.Event(topic, body)
}

func join(t *testing.T, control *testcontrol.Server, d device) *Xenon {
	return joinAs(t, d, &member{app: app{reply: phoneApp}, control: control})
}

// joinAs is join with m as the device's app.
func joinAs(t *testing.T, d device, m *member) *Xenon {
	d.Dir, d.Files = t.TempDir(), t.TempDir()
	settings, _ := json.Marshal(d)
	x, err := New(string(settings), m)
	if err != nil {
		t.Fatal(err)
	}
	m.x = x
	x.config.ControlURL = m.control.HTTPTestServer.URL
	x.config.HostPort = 0 // each its own host, though all run on this computer
	t.Cleanup(x.Stop)
	if err := x.Start(); err != nil {
		t.Fatal(err)
	}
	return x
}

// A plugin written on the phone tells the Mac's app, whose Plugins page lists
// the phone's too.
func TestPluginsChangedElsewhere(t *testing.T) {
	control := nettest.Control(t)
	phone := join(t, control, device{Hostname: "phone", State: network.State{Platform: network.Android}})
	mac := &member{app: app{reply: phoneApp}, control: control}
	joinAs(t, device{Hostname: "mac", State: network.State{Platform: network.MacOS}}, mac)

	err := phone.plugins.Write(plugins.Text{Name: "evening-ring", Title: "Evening ring", About: "Rings.", When: []plugins.Trigger{{On: "run"}}, Tools: []string{"notify"}, Code: "1"})
	if err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if _, ok := mac.told.Load("plugins"); ok {
			return
		}
		phone.plugins.Changed() // until the devices are linked
		time.Sleep(200 * time.Millisecond)
	}
	t.Error("the Mac's app was never told of the phone's plugin")
}

// A phone's own agent may press on the phone through another device's
// keyboard, directly or through a device in between, but another xenon app
// on the phone, such as a store build, gets no tool of it at all.
func TestOnlyTheAgentBesideIsRefused(t *testing.T) {
	wait.Limit = time.Second // the mac's press waits this long for the phone's screen, which never shows
	t.Cleanup(func() { wait.Limit = time.Minute })
	control := nettest.Control(t)
	phone := join(t, control, device{Hostname: "phone", State: network.State{Platform: network.Android}, Tools: []string{"tap", "act_on_notice"}})
	phone2 := join(t, control, device{Hostname: "phone2", State: network.State{Platform: network.Android}})
	mac := join(t, control, device{Hostname: "mac", State: network.State{Platform: network.MacOS}})
	join(t, control, device{Hostname: "tv", State: network.State{Platform: network.AndroidTV}})
	host := phone.net.HostOf("phone")
	phone2.net.SetState(func(s *network.State) { s.Host = host })
	mac.net.SetState(func(s *network.State) { s.BuddyFor = []string{"phone"} })
	for range 100 { // until the phone knows phone2's host
		if phone.net.HostOf("phone2") == host && mac.net.HostOf("phone") == host {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	press := map[string]any{"device": "mac", "tool": "bluetooth_tap", "arguments": map[string]any{"device": "phone", "x": 500, "y": 500}}
	if got := useDevice(t, phone, press); strings.Contains(got, "control.") {
		t.Errorf("the phone was refused a press on itself through the mac: %s", got)
	}
	through := map[string]any{"device": "tv", "tool": "use_device", "arguments": press}
	if got := useDevice(t, phone, through); strings.Contains(got, "control.") {
		t.Errorf("the phone was refused a press on itself through the tv and the mac: %s", got)
	}
	for tool, args := range map[string]map[string]any{
		"tap":           {"ref": "e1"},
		"list_files":    {},
		"send_files":    {"files": []string{"notes.txt"}, "to": "phone2"},
		"act_on_notice": {"key": "k", "do": "dismiss"},
	} {
		call := map[string]any{"device": "phone", "tool": tool, "arguments": args}
		if got := useDevice(t, phone2, call); !strings.Contains(got, "xenon acts here only for your other devices") {
			t.Errorf("phone2 used %s of the phone it runs on: %s", tool, got)
		}
	}
}

// useDevice has x's own model call use_device with args, and returns what
// it said.
func useDevice(t *testing.T, x *Xenon, args map[string]any) string {
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), ownTools{x}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "use_device", Arguments: args})
	if err != nil {
		return err.Error()
	}
	return res.Content[0].(*mcp.TextContent).Text
}
