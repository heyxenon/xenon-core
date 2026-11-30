package plugins

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var morning = time.Date(2026, 11, 29, 7, 30, 0, 0, time.UTC)

func TestCheck(t *testing.T) {
	ok := Text{Name: "evening-ring", Title: "Evening ring", About: "Rings at 9.", When: "0 21 * * *", Code: "1"}
	if err := check(ok, morning); err != nil {
		t.Fatal(err)
	}
	for _, when := range []string{"", "every day", "*/5 * * * *", "0,5 8 * * *"} {
		t.Run(when, func(t *testing.T) {
			bad := ok
			bad.When = when
			if check(bad, morning) == nil {
				t.Errorf("%q passes", when)
			}
		})
	}
	for _, name := range []string{"", "../x", "Evening", "a/b"} {
		bad := ok
		bad.Name = name
		if check(bad, morning) == nil {
			t.Errorf("the name %q passes", name)
		}
	}
}

func TestDue(t *testing.T) {
	at8 := time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)
	if !due("0 8 * * *", at8.Add(-time.Minute), at8) {
		t.Error("8:00 isn't due in the minute up to it")
	}
	if due("0 8 * * *", at8, at8.Add(time.Minute)) {
		t.Error("8:00 is due again in the minute after it")
	}
}

// Writing a plugin again turns it off, since the person hasn't seen its new code.
func TestWriteTurnsOff(t *testing.T) {
	var told int
	p := &Plugins{Dir: t.TempDir(), Zone: time.UTC, Tell: func(string, any) { told++ }}
	text := Text{Name: "evening-ring", Title: "Evening ring", About: "Rings at 9.", When: "0 21 * * *", Code: "1"}
	if err := p.Write(text); err != nil {
		t.Fatal(err)
	}
	if err := p.SetOn(text.Name, true); err != nil {
		t.Fatal(err)
	}
	if err := p.Write(text); err != nil {
		t.Fatal(err)
	}
	list, err := p.List()
	if err != nil || len(list) != 1 || list[0].On {
		t.Fatalf("lists %+v, %v; want it off", list, err)
	}
	if err := p.Remove(text.Name); err != nil {
		t.Fatal(err)
	}
	if err := p.SetOn(text.Name, true); err == nil || err.Error() != "There is no plugin called evening-ring." {
		t.Errorf("turning on a removed plugin gave %v", err)
	}
	if told != 4 {
		t.Errorf("told the app %d times; want 4", told)
	}
}

// A run reaches only the plugin's own tools, gets their answers, and fails
// with what the code threw.
func TestRun(t *testing.T) {
	tools := fakeTools(t)
	plugin := Plugin{Text: Text{Title: "Evening ring", Tools: []string{"ring"}}}
	for code, want := range map[string]string{
		`if (xenon.call("ring", {}).rang !== true) throw new Error("no ring")`: "",
		`xenon.call("tap", {})`:   "tap isn't one of the tools Evening ring may use.",
		`throw new Error("late")`: "Error: late",
	} {
		plugin.Code = code
		got := ""
		if err := run(t.Context(), tools, plugin); err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%s failed with %q; want %q", code, got, want)
		}
	}
}

func TestRunStops(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	err := run(ctx, fakeTools(t), Plugin{Text: Text{Code: "for (;;) {}"}})
	if err == nil || !strings.HasPrefix(err.Error(), "Stopped") {
		t.Errorf("an endless run ended with %v", err)
	}
}

// fakeTools serves the tool ring, which answers {"rang": true}.
func fakeTools(t *testing.T) mcp.Transport {
	server := mcp.NewServer(&mcp.Implementation{Name: "fake"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "ring"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return nil, map[string]bool{"rang": true}, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "tap"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return nil, nil, errors.New("tapped")
	})
	return transport{server}
}

// transport connects to server on a new connection each time, as the
// device's own tools do.
type transport struct{ server *mcp.Server }

func (f transport) Connect(ctx context.Context) (mcp.Connection, error) {
	client, server := mcp.NewInMemoryTransports()
	if _, err := f.server.Connect(ctx, server, nil); err != nil {
		return nil, err
	}
	return client.Connect(ctx)
}
