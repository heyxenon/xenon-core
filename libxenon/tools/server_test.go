package tools

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon/libxenon/network"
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
		{"tap", map[string]any{"ref": "e1", "twice": true}, "There is no argument called twice."},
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
// and fails with Need's words when they don't.
func TestAppToolNeeds(t *testing.T) {
	runs := 0
	answer := func(context.Context, string, map[string]any) (map[string]any, error) {
		runs++
		if runs == 1 {
			return nil, errors.New(`{"needs":["your calendar"]}`)
		}
		return map[string]any{"events": 0.0}, nil
	}
	var asked []string
	allow := true
	need := func(_ context.Context, accesses []string) error {
		asked = append(asked, accesses...)
		if !allow {
			return errors.New("The person chose Not now.")
		}
		return nil
	}
	s, err := Server(Device{Platform: network.Android, AppTools: []string{"device_state"}, RunOnApp: answer, Need: need})
	if err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), s, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "device_state"})
	if err != nil || res.IsError || runs != 2 || !slices.Equal(asked, []string{"your calendar"}) {
		t.Fatalf("got %+v, %v after %d runs, asking for %v", res, err, runs, asked)
	}

	runs, allow = 0, false
	res, err = session.CallTool(t.Context(), &mcp.CallToolParams{Name: "device_state"})
	if err != nil || !res.IsError || runs != 1 || res.Content[0].(*mcp.TextContent).Text != "The person chose Not now." {
		t.Fatalf("got %+v, %v after %d runs", res, err, runs)
	}
}
