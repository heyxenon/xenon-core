package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"tailscale.com/ipn"
	"tailscale.com/tsnet"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"

	"github.com/heyxenon/xenon/libxenon/internal/nettest"
)

func TestRemoveOnlyInTheCallersNetwork(t *testing.T) {
	control := nettest.People(t)
	api := &fakeHeadscale{}
	url := startServer(t, control, api)

	phone := join(t, control, "phone")
	stranger := join(t, control, "stranger")
	api.add(node{ID: "1", GivenName: "phone", NodeKey: nodeKey(t, phone)}, network(t, phone))
	api.add(node{ID: "2", GivenName: "tablet", NodeKey: "nodekey:2"}, network(t, phone))
	api.add(node{ID: "3", GivenName: "laptop", NodeKey: nodeKey(t, stranger)}, network(t, stranger))

	tests := []struct {
		from   *tsnet.Server
		device string
		want   int
	}{
		{stranger, "tablet", http.StatusNotFound}, // another network's device
		{phone, "laptop", http.StatusNotFound},    // another network's device
		{phone, "phone", http.StatusBadRequest},   // itself
		{phone, "tablet", http.StatusNoContent},
	}
	for _, test := range tests {
		if got := remove(t, test.from, url, test.device); got != test.want {
			t.Errorf("%s removing %s: got %d, want %d", test.from.Hostname, test.device, got, test.want)
		}
	}
	if got := api.deletedIDs(); !slices.Equal(got, []string{"2"}) {
		t.Errorf("deleted %v, want only the tablet", got)
	}
}

// startServer runs the server as a device of its own and returns its URL.
func startServer(t *testing.T, control *testcontrol.Server, api *fakeHeadscale) string {
	headscaleAPI := httptest.NewServer(api)
	t.Cleanup(headscaleAPI.Close)

	device := join(t, control, "xenon-devices")
	whois, err := device.LocalClient()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := device.Listen("tcp", port)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{headscale: headscale{url: headscaleAPI.URL, apiKey: "key", client: headscaleAPI.Client()}, whois: whois}
	go http.Serve(listener, s.routes())

	ip, _ := device.TailscaleIPs()
	return "http://" + ip.String() + port
}

// join signs a device into control; each device is a network of its own.
func join(t *testing.T, control *testcontrol.Server, name string) *tsnet.Server {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	device := &tsnet.Server{Hostname: name, Dir: t.TempDir(), ControlURL: control.HTTPTestServer.URL, Logf: logger.Discard}
	t.Cleanup(func() { device.Close() })

	client, err := device.LocalClient()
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
			notify, err := watcher.Next()
			if err != nil {
				return
			}
			if notify.BrowseToURL != nil {
				control.CompleteAuth(*notify.BrowseToURL)
			}
		}
	}()
	if _, err := device.Up(ctx); err != nil {
		t.Fatal(err)
	}
	return device
}

func remove(t *testing.T, from *tsnet.Server, url, device string) int {
	t.Helper()
	body := `{"device":"` + device + `"}`
	response, err := from.HTTPClient().Post(url+"/remove", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	return response.StatusCode
}

func network(t *testing.T, device *tsnet.Server) string {
	status, err := device.Up(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return strconv.FormatInt(int64(status.Self.UserID), 10)
}

func nodeKey(t *testing.T, device *tsnet.Server) string {
	status, err := device.Up(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return status.Self.PublicKey.String()
}

// fakeHeadscale answers Headscale's node list and delete, and notes deletes.
type fakeHeadscale struct {
	mu      sync.Mutex
	nodes   []node
	deleted []string
}

func (f *fakeHeadscale) add(n node, network string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n.User.ID = network
	f.nodes = append(f.nodes, n)
}

func (f *fakeHeadscale) deletedIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.deleted)
}

func (f *fakeHeadscale) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer key" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/v1/node" {
		json.NewEncoder(w).Encode(map[string][]node{"nodes": f.nodes})
		return
	}
	id, found := strings.CutPrefix(r.URL.Path, "/api/v1/node/")
	if r.Method != http.MethodDelete || !found {
		http.NotFound(w, r)
		return
	}
	f.deleted = append(f.deleted, id)
	f.nodes = slices.DeleteFunc(f.nodes, func(n node) bool { return n.ID == id })
}
