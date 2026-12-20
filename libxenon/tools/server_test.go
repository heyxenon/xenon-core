package tools

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/permissions"
)

// bluetoothTools run wherever a model may drive a paired device, pressing
// through whichever device of the network is its keyboard.
var bluetoothTools = []string{"bluetooth_key", "bluetooth_status", "bluetooth_swipe", "bluetooth_tap", "bluetooth_type"}

func TestServer(t *testing.T) {
	for _, c := range []struct {
		platform  network.Platform
		app, want []string
	}{
		{network.Android, []string{"device_state", "set_timer"}, append(bluetoothTools, "delete_skill", "device_state", "devices", "list_files", "list_plugins", "list_skills", "list_triggers", "notify", "read_skill", "remove_plugin", "send_files", "set_timer", "share_screen", "signal", "use_device", "write_plugin", "write_skill")},
		{network.Android, []string{"device_state"}, append(bluetoothTools, "delete_skill", "device_state", "devices", "list_files", "list_plugins", "list_skills", "list_triggers", "notify", "read_skill", "remove_plugin", "send_files", "share_screen", "signal", "use_device", "write_plugin", "write_skill")},
		{network.MacOS, []string{"set_timer"}, append(bluetoothTools, "delete_skill", "devices", "list_files", "list_plugins", "list_skills", "list_triggers", "notify", "read_skill", "remove_plugin", "send_files", "share_screen", "signal", "use_device", "write_plugin", "write_skill")},
		{network.IOS, nil, append(bluetoothTools, "delete_skill", "devices", "list_files", "list_plugins", "list_skills", "list_triggers", "notify", "read_skill", "remove_plugin", "send_files", "share_screen", "signal", "use_device", "write_plugin", "write_skill")},
	} {
		s, err := Server(Device{Platform: c.platform, AppTools: c.app})
		if err != nil {
			t.Fatal(err)
		}
		session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), s, nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for tl, err := range session.Tools(t.Context(), nil) {
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, tl.Name)
			if tl.OutputSchema != nil {
				t.Errorf("%s publishes an output schema", tl.Name)
			}
			if tl.Name == "device_state" && c.platform == network.Android && tl.Description != "Whether the screen is on and locked, battery and orientation." {
				t.Errorf("Android's device_state reads %q", tl.Description)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s with %v gets %v, want %v", c.platform, c.app, got, c.want)
		}
	}
	if _, err := Server(Device{Platform: network.Android, AppTools: []string{"device_state", "fly"}}); err == nil {
		t.Error("an app tool not in the catalogue was accepted")
	}
}

// Arguments that don't fit a tool's schema come back as a sentence saying
// what the argument takes.
func TestPlainArguments(t *testing.T) {
	answer := func(context.Context, string, map[string]any) (map[string]any, error) { return map[string]any{}, nil }
	s, err := Server(Device{Platform: network.Android, AppTools: []string{"tap", "tap_at", "swipe", "do"}, RunOnApp: answer})
	if err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), s, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"tap_at", map[string]any{"x": 1500, "y": 10}, "x is 0 to 1000."},
		{"tap_at", map[string]any{"x": "left", "y": 10}, "x is a whole number."},
		{"send_files", map[string]any{"files": []any{}, "to": "phone"}, "Give at least one file."},
		{"swipe", map[string]any{"direction": "sideways"}, "direction is up, down, left or right."},
		{"tap", map[string]any{}, "ref is missing."},
		{"tap", map[string]any{"ref": "e1", "twice": true}, "There is no argument called twice; it takes ref."},
		{"do", map[string]any{"steps": []any{map[string]any{"swipe": "up", "tap": "x"}}}, "Step 1 has swipe and tap; give each step just one."},
		{"do", map[string]any{"steps": []any{map[string]any{"tap": "OK"}, map[string]any{}}}, "Step 2 is empty."},
		{"do", map[string]any{"steps": []any{map[string]any{"tap": 5}}}, "Step 1's tap takes text."},
		{"do", map[string]any{"steps": []any{}}, "Give at least one step."},
	} {
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
		if err != nil || !res.IsError || res.Content[0].(*mcp.TextContent).Text != c.want {
			t.Errorf("%s %v gave %+v, %v; want %q", c.tool, c.args, res.Content, err, c.want)
		}
	}

	// The watch's vibrate takes a list whose name isn't a plural.
	want := "Item 2 of pattern is 0 to 5000."
	if got := argumentProblem(schemaOf("vibrate"), json.RawMessage(`{"pattern":[100,99999]}`)); got != want {
		t.Errorf("vibrate's pattern gave %q; want %q", got, want)
	}
}

// An app tool that lacks an access runs again once the person allows it,
// and fails with the refusal when they don't.
func TestAppToolNeeds(t *testing.T) {
	var runs atomic.Int32
	answer := func(context.Context, string, map[string]any) (map[string]any, error) {
		if runs.Add(1) == 1 {
			return nil, errors.New(`{"needs":["your calendar"]}`)
		}
		return map[string]any{"events": 0.0}, nil
	}
	var allowed atomic.Bool
	allowed.Store(true)
	asking := permissions.New(permissions.App{
		Granted: func(context.Context, []string) (map[string]bool, error) {
			return map[string]bool{"your calendar": allowed.Load()}, nil
		},
		Show: func(permissions.Card) {},
	})
	s, err := Server(Device{Platform: network.Android, AppTools: []string{"device_state"}, RunOnApp: answer, Permissions: asking})
	if err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), s, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "device_state"})
	if err != nil || res.IsError || runs.Load() != 2 {
		t.Fatalf("got %+v, %v after %d runs", res, err, runs.Load())
	}

	runs.Store(0)
	allowed.Store(false)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "device_state"}); err == nil || runs.Load() != 1 {
		t.Fatalf("went ahead: %v after %d runs", err, runs.Load())
	}
}

// Acting tools run one at a time on a device, whoever calls them; the other
// tools don't wait for them.
func TestOneActor(t *testing.T) {
	var running atomic.Int32
	var overlapped atomic.Bool
	release := make(chan struct{})
	answer := func(ctx context.Context, name string, _ map[string]any) (map[string]any, error) {
		if name == "device_state" {
			return map[string]any{}, nil
		}
		if running.Add(1) > 1 {
			overlapped.Store(true)
		}
		defer running.Add(-1)
		<-release
		return map[string]any{}, nil
	}
	s, err := Server(Device{Platform: network.Android, AppTools: []string{"tap_at", "device_state"}, RunOnApp: answer})
	if err != nil {
		t.Fatal(err)
	}
	open := func() *mcp.ClientSession {
		session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), s, nil)
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	done := make(chan string)
	for range 3 {
		session := open()
		go func() {
			res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "tap_at", Arguments: map[string]any{"x": 1, "y": 1}})
			if err != nil {
				done <- err.Error()
				return
			}
			done <- firstText(res)
		}()
	}
	for running.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	if got := call(t, open(), "device_state", map[string]any{}); got != "" {
		t.Errorf("device_state failed: %s", got)
	}
	close(release)
	for range 3 {
		<-done
	}
	if overlapped.Load() {
		t.Error("two acting tools ran at once")
	}
}

// A Bluetooth tool waits only for others acting on its paired device.
func TestScreenOf(t *testing.T) {
	for name, want := range map[string]string{"tap_at": "", "bluetooth_tap": "bluetooth ipad"} {
		call := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: name, Arguments: json.RawMessage(`{"device":"ipad"}`)}}
		if got := screenOf(call); got != want {
			t.Errorf("screenOf(%s) = %q, want %q", name, got, want)
		}
	}
}
