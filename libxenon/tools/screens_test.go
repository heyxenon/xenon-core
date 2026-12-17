package tools

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon-core/libxenon/control"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// fakeDevice is one device of a network of tool servers in the test, which
// notes what its tools asked of it.
type fakeDevice struct {
	locked   bool
	state    network.State     // its own, which says whose keyboard it is
	pictures map[string][]byte // the screens it shows, by device

	mu  sync.Mutex
	did []string
}

func (f *fakeDevice) note(what string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did = append(f.did, what)
}

func (f *fakeDevice) done() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.did)
}

// fakeNetwork runs a tool server for each device, all online, each reaching
// the others in memory, and returns a session with the tools of the first.
func fakeNetwork(t *testing.T, names []string, devices map[string]*fakeDevice) *mcp.ClientSession {
	servers := map[string]*Tools{}
	reach := func(name string) mcp.Transport { return servers[name] }
	for _, name := range names {
		f := devices[name]
		var peers []network.Peer
		for _, other := range names {
			if other != name {
				peers = append(peers, network.Peer{Name: other, Online: true, State: devices[other].state})
			}
		}
		s, err := Server(Device{
			Platform: network.Android,
			AppTools: []string{"device_state"},
			RunOnApp: func(context.Context, string, map[string]any) (map[string]any, error) {
				return map[string]any{"locked": f.locked}, nil
			},
			SelfName: func() (string, error) { return name, nil },
			Peers:    func(context.Context) ([]network.Peer, error) { return peers, nil },
			Reach:    reach,
			Screens: Screens{
				StopShowing: func() { f.note("stop showing") },
				Watch: func(_ context.Context, device string, control bool) error {
					if control {
						f.note("watch and control " + device)
					} else {
						f.note("watch " + device)
					}
					return nil
				},
				Unwatch: func(device string) { f.note("unwatch " + device) },
				Shows:   func(device string) bool { return f.pictures[device] != nil },
				Picture: func(_ context.Context, device string) ([]byte, error) {
					if f.pictures[device] == nil {
						return nil, errors.New("not shown")
					}
					return f.pictures[device], nil
				},
			},
			Bluetooth: Bluetooth{
				Press: func(_ context.Context, device string, inputs []control.Input) error {
					f.note("press on " + device)
					return nil
				},
				State: func() network.State { return f.state },
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		servers[name] = s
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), reach(names[0]), nil)
	if err != nil {
		t.Fatal(err)
	}
	return session
}

// call runs a tool and returns its error's text, or "" when it worked.
func call(t *testing.T, session *mcp.ClientSession, tool string, args map[string]any) string {
	t.Helper()
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		return firstText(res)
	}
	return ""
}

// Asked on the phone to show the Mac on the TV, the TV shows it, with no one
// asked on the Mac, and stop ends it on the TV; the phone can watch its own
// screen for its tools.
func TestShareScreen(t *testing.T) {
	phone, mac, tv := &fakeDevice{}, &fakeDevice{}, &fakeDevice{}
	session := fakeNetwork(t, []string{"phone", "mac", "tv"}, map[string]*fakeDevice{"phone": phone, "mac": mac, "tv": tv})

	if got := call(t, session, "share_screen", map[string]any{"device": "mac", "on": "tv", "control": true}); got != "" {
		t.Fatal(got)
	}
	if !slices.Equal(tv.done(), []string{"watch and control mac"}) || len(mac.done()) > 0 || len(phone.done()) > 0 {
		t.Errorf("the phone did %v, the mac %v, the tv %v", phone.done(), mac.done(), tv.done())
	}
	if got := call(t, session, "share_screen", map[string]any{"device": "mac", "on": "tv", "stop": true}); got != "" {
		t.Fatal(got)
	}
	if got := tv.done(); got[len(got)-1] != "unwatch mac" {
		t.Errorf("after stop, the tv did %v", got)
	}
	if got := call(t, session, "share_screen", map[string]any{}); got != "" {
		t.Errorf("showing the phone its own screen said %q", got)
	}
	if got := phone.done(); len(got) == 0 || got[len(got)-1] != "watch phone" {
		t.Errorf("shown its own screen, the phone did %v", got)
	}
	if got := call(t, session, "share_screen", map[string]any{"control": true}); got == "" {
		t.Error("the phone took control of itself")
	}
}
