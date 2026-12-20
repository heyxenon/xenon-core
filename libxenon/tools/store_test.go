//go:build store

package tools

import (
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon-core/libxenon/network"
)

// A store build serves no tool that acts on its own device, even when its
// app runs them, and keeps the rest: the Bluetooth tools and plugins too.
func TestStoreServesNoOwnDeviceTool(t *testing.T) {
	tools, err := Server(Device{Platform: network.Android, AppTools: []string{"tap", "screen", "open_app", "read_notices", "act_on_notice"}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), tools, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var served []string
	for _, tool := range list.Tools {
		served = append(served, tool.Name)
	}
	for _, name := range []string{"tap", "screen"} {
		if slices.Contains(served, name) {
			t.Errorf("the store build serves %s", name)
		}
	}
	for _, name := range []string{"bluetooth_tap", "write_plugin", "read_notices", "act_on_notice", "open_app"} {
		if !slices.Contains(served, name) {
			t.Errorf("the store build lacks %s", name)
		}
	}
}
