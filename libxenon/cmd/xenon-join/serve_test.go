package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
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
// the phone's network under its own name, as its old offline copy is
// deleted first. The code works once.
func TestAddingADeviceByItsCode(t *testing.T) {
	control := nettest.Control(t)
	api := &fakeHeadscale{control: control}
	waitingURL, memberURL := startServer(t, control, api)
	phone := networktest.Join(t, control, "phone")

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	codes := make(chan string, 1)
	joined := make(chan error, 1)
	go func() {
		c := network.Config{ControlURL: control.HTTPTestServer.URL, JoinSeconds: 60, PeerPort: 8790, Hostname: "watch", Dir: t.TempDir()}
		watch, err := network.Ask(ctx, c, func(link string) {
			code, err := network.AskCode(ctx, waitingURL, link, "watch")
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
		t.Errorf("deleted %v, want only the old offline watch, 1", got)
	}

	if err := phone.Add(ctx, memberURL, code); !isWord(err, "devices.add_wrong_code") {
		t.Errorf("the code typed again: %v", err)
	}
}

// startServer runs the server as a device of its own, and returns where a
// device waiting asks for a code and where a device in the network adds one.
func startServer(t *testing.T, control *testcontrol.Server, api *fakeHeadscale) (waitingURL, memberURL string) {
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
	s := newServer(headscale{url: headscaleAPI.URL, key: "key", client: headscaleAPI.Client()}, whois)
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
// would. Its person has an old copy of the watch offline, which alone may be
// deleted, a phone online, and another device offline under another name.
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
			w.Write([]byte(`{"nodes":[{"id":"1","name":"watch","online":false},{"id":"2","name":"phone","online":true},{"id":"3","name":"watch-old","online":false}]}`))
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
		f.control.CompleteAuth("/auth/" + asked.AuthID)
		w.Write([]byte(`{"node":{}}`))
	default:
		http.NotFound(w, r)
	}
}
