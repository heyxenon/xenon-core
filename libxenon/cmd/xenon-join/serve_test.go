package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"tailscale.com/ipn"
	"tailscale.com/tsnet"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"

	"github.com/heyxenon/xenon/libxenon/internal/nettest"
	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/network/networktest"
)

// A watch shows a code, a phone in the network types it, and the watch joins
// the phone's network, its old offline copy there deleted first so it keeps
// its name. The code works once.
func TestAddingADeviceByItsCode(t *testing.T) {
	control := nettest.Control(t)
	api := &fakeHeadscale{control: control}
	devices := keptDevices(t, map[string]string{"1": "watch-id", "3": "another-watch-id"})
	waitingURL, memberURL := startServer(t, control, api, devices)
	phone := networktest.Join(t, control, "phone")

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	codes := make(chan string, 1)
	joined := make(chan error, 1)
	go func() {
		c := network.Config{ControlURL: control.HTTPTestServer.URL, JoinSeconds: 60, PeerPort: 8790, Hostname: "watch", Dir: t.TempDir()}
		watch, err := network.Ask(ctx, c, func(link string) {
			code, err := network.AskCode(ctx, waitingURL, link, "watch-id")
			if err != nil {
				t.Error(err)
			}
			codes <- code.Code
		})
		if err == nil {
			watch.Close()
		}
		joined <- err
	}()

	code := <-codes
	if err := phone.Add(ctx, memberURL, code); err != nil {
		t.Fatal(err)
	}
	if err := <-joined; err != nil {
		t.Fatal(err)
	}
	if want := "person-123"; api.addedTo() != want { // the one person nettest signs everyone in as
		t.Errorf("added to %q, want %q", api.addedTo(), want)
	}
	if got := api.deletedNodes(); !slices.Equal(got, []string{"1"}) {
		t.Errorf("deleted %v, want only the watch's old copy, 1", got)
	}
	if devices.of("1") != "" || devices.of(addedNode) != "watch-id" {
		t.Errorf("kept %v", devices.byNode)
	}

	if err := phone.Add(ctx, memberURL, code); !isWord(err, "devices.add_wrong_code") {
		t.Errorf("the code typed again: %v", err)
	}
}

// Two devices with the same name are both kept when a third joins: only the
// DeviceID tells a device's old copy.
func TestOtherDevicesKept(t *testing.T) {
	api := &fakeHeadscale{}
	headscaleAPI := httptest.NewServer(api)
	t.Cleanup(headscaleAPI.Close)
	devices := keptDevices(t, map[string]string{"1": "watch-id", "3": "another-watch-id"})
	h := headscale{url: headscaleAPI.URL, key: "key", client: headscaleAPI.Client(), devices: devices}

	if err := h.register(t.Context(), 123, waiting{registration: "r", device: "third-watch-id"}); err != nil {
		t.Fatal(err)
	}
	if got := api.deletedNodes(); len(got) != 0 {
		t.Errorf("deleted %v, want none", got)
	}
	if devices.of("1") != "watch-id" || devices.of("3") != "another-watch-id" {
		t.Errorf("kept %v", devices.byNode)
	}
}

// addedNode is the ID the fake Headscale gives the device it registers.
const addedNode = "9"

// keptDevices is a devices store holding byNode.
func keptDevices(t *testing.T, byNode map[string]string) *devices {
	d, err := openDevices(filepath.Join(t.TempDir(), "devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	for node, device := range byNode {
		if err := d.add(node, device); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// startServer runs the server as a device of its own, and returns where a
// device waiting asks for a code and where a device in the network adds one.
func startServer(t *testing.T, control *testcontrol.Server, api *fakeHeadscale, devices *devices) (waitingURL, memberURL string) {
	headscaleAPI := httptest.NewServer(api)
	t.Cleanup(headscaleAPI.Close)

	node := joinService(t, control)
	whois, err := node.LocalClient()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := node.Listen("tcp", memberPort)
	if err != nil {
		t.Fatal(err)
	}
	s := newServer(headscale{url: headscaleAPI.URL, key: "key", client: headscaleAPI.Client(), devices: devices}, whois)
	waiting, members := http.NewServeMux(), http.NewServeMux()
	s.waitingRoutes(waiting)
	s.memberRoutes(members)
	go http.Serve(listener, members)
	outside := httptest.NewServer(waiting)
	t.Cleanup(outside.Close)
	return outside.URL, "http://xenon-join" + memberPort
}

// joinService signs the service in to control as xenon-join.
func joinService(t *testing.T, control *testcontrol.Server) *tsnet.Server {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	node := &tsnet.Server{Hostname: "xenon-join", Dir: t.TempDir(), ControlURL: control.HTTPTestServer.URL, Logf: logger.Discard}
	t.Cleanup(func() { node.Close() })
	client, err := node.LocalClient()
	if err != nil {
		t.Fatal(err)
	}
	watcher, err := client.WatchIPNBus(ctx, ipn.NotifyInitialState)
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	go func() {
		for {
			msg, err := watcher.Next()
			if err != nil {
				return
			}
			if msg.BrowseToURL != nil {
				control.CompleteAuth(*msg.BrowseToURL)
			}
		}
	}()
	if _, err := node.Up(ctx); err != nil {
		t.Fatal(err)
	}
	return node
}

func isWord(err error, key string) bool {
	var word *words.Word
	return errors.As(err, &word) && word.Key == key
}

// fakeHeadscale answers Headscale's user lookup, node list and deletion, and
// registration, signing the registered device in to control as the real one
// would. Its person has two watches offline, both named "watch", and a phone
// online.
type fakeHeadscale struct {
	control *testcontrol.Server
	mu      sync.Mutex
	user    string   // whom the last device was added to
	deleted []string // the IDs of the nodes deleted
}

func (f *fakeHeadscale) addedTo() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.user
}

func (f *fakeHeadscale) deletedNodes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.deleted
}

func (f *fakeHeadscale) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer key" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v1/user":
		id := r.URL.Query().Get("id")
		fmt.Fprintf(w, `{"users":[{"id":%q,"name":"person-%s"}]}`, id, id)
	case "GET /api/v1/node":
		if r.URL.Query().Get("user") == "person-123" {
			w.Write([]byte(`{"nodes":[{"id":"1","name":"watch","online":false},{"id":"2","name":"phone","online":true},{"id":"3","name":"watch","online":false}]}`))
		} else {
			w.Write([]byte(`{"nodes":[]}`))
		}
	case "DELETE /api/v1/node/1", "DELETE /api/v1/node/2", "DELETE /api/v1/node/3":
		f.mu.Lock()
		f.deleted = append(f.deleted, path.Base(r.URL.Path))
		f.mu.Unlock()
		w.Write([]byte(`{}`))
	case "POST /api/v1/auth/register":
		var asked struct{ User, AuthID string }
		json.NewDecoder(r.Body).Decode(&asked)
		f.mu.Lock()
		f.user = asked.User
		f.mu.Unlock()
		if f.control != nil {
			f.control.CompleteAuth("/auth/" + asked.AuthID)
		}
		fmt.Fprintf(w, `{"node":{"id":%q}}`, addedNode)
	default:
		http.NotFound(w, r)
	}
}
