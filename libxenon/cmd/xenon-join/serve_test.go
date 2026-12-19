package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"tailscale.com/ipn"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"

	"github.com/heyxenon/xenon-core/libxenon/internal/nettest"
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/network/networktest"
)

// A watch shows a code, a phone in the network types it, and the watch joins
// the phone's network, its old offline copy there deleted first so it keeps
// its name. The code works once.
func TestAddingADeviceByItsCode(t *testing.T) {
	control := nettest.Control(t)
	api := &fakeHeadscale{control: control, nodes: twoWatchesAndAPhone}
	devices := keptDevices(t, map[string]string{"1": "watch-id", "3": "another-watch-id"})
	waitingURL, memberURL := startServer(t, control, api, zitadel{}, devices)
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
	api := &fakeHeadscale{nodes: twoWatchesAndAPhone}
	headscaleAPI := httptest.NewServer(api)
	t.Cleanup(headscaleAPI.Close)
	devices := keptDevices(t, map[string]string{"1": "watch-id", "3": "another-watch-id"})
	h := headscale{url: headscaleAPI.URL, key: "key", client: headscaleAPI.Client(), devices: devices}

	if err := h.register(t.Context(), 123, waiting{registration: "r", id: "third-watch-id"}); err != nil {
		t.Fatal(err)
	}
	if got := api.deletedNodes(); len(got) != 0 {
		t.Errorf("deleted %v, want none", got)
	}
	if devices.of("1") != "watch-id" || devices.of("3") != "another-watch-id" {
		t.Errorf("kept %v", devices.byNode)
	}
}

// A phone removes another device of its network, but not itself, nor a
// device of another network; and another network's device can't remove one
// of the phone's.
func TestRemovingOnlyInTheCallersNetwork(t *testing.T) {
	control := nettest.People(t)
	api := &fakeHeadscale{}
	devices := keptDevices(t, map[string]string{"20": "tablet-id"})
	_, memberURL := startServer(t, control, api, zitadel{}, devices)
	phone := networktest.Join(t, control, "phone")
	stranger := networktest.Join(t, control, "stranger")
	phoneNode := nodeOf(t, control, "phone")
	api.setNodes(phoneNode, fakeNode{ID: "20", GivenName: "tablet", user: phoneNode.user}, nodeOf(t, control, "stranger"))

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	refused := []struct {
		from   *network.Node
		device string
	}{
		{stranger, "tablet"},
		{phone, "stranger"},
		{phone, "phone"},
	}
	for _, r := range refused {
		if err := r.from.Remove(ctx, memberURL, r.device); !isWord(err, "devices.remove_couldnt") {
			t.Errorf("%s removing %s: %v", r.from.Name, r.device, err)
		}
	}
	if err := phone.Remove(ctx, memberURL, "tablet"); err != nil {
		t.Fatal(err)
	}
	if got := api.deletedNodes(); !slices.Equal(got, []string{"20"}) {
		t.Errorf("deleted %v, want only the tablet, 20", got)
	}
	if devices.of("20") != "" {
		t.Errorf("kept %v", devices.byNode)
	}
}

// A phone deletes its own network: the person's sign-in, each device of it,
// itself last, then the network's user. Another network's devices and
// account stay.
func TestDeletingOnlyTheCallersNetwork(t *testing.T) {
	control := nettest.People(t)
	signIns := startZitadel(t)
	api := &fakeHeadscale{issuer: signIns.url}
	devices := keptDevices(t, map[string]string{"20": "tablet-id"})
	_, memberURL := startServer(t, control, api, signIns.zitadel, devices)
	phone := networktest.Join(t, control, "phone")
	networktest.Join(t, control, "stranger")
	phoneNode := nodeOf(t, control, "phone")
	api.setNodes(phoneNode, fakeNode{ID: "20", GivenName: "tablet", user: phoneNode.user}, nodeOf(t, control, "stranger"))

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if err := phone.DeleteNetwork(ctx, memberURL); err != nil {
		t.Fatal(err)
	}
	if got, want := api.deletedNodes(), []string{"20", phoneNode.ID}; !slices.Equal(got, want) {
		t.Errorf("deleted nodes %v, want %v: the tablet, then the phone", got, want)
	}
	if got, want := api.deletedUsers(), []string{phoneNode.user}; !slices.Equal(got, want) {
		t.Errorf("deleted users %v, want only the phone's, %v", got, want)
	}
	if got, want := signIns.deletedUsers(), []string{strings.TrimPrefix(phoneNode.user, "person-")}; !slices.Equal(got, want) {
		t.Errorf("deleted sign-ins %v, want only the phone's, %v", got, want)
	}
	if devices.of("20") != "" {
		t.Errorf("kept %v", devices.byNode)
	}
}

// A network whose sign-in can't be deleted, here as Zitadel isn't set up,
// stays whole, so the person can ask again.
func TestDeletingKeepsTheNetworkWhenTheSignInStays(t *testing.T) {
	control := nettest.People(t)
	api := &fakeHeadscale{issuer: "https://auth.example"}
	_, memberURL := startServer(t, control, api, zitadel{}, keptDevices(t, nil))
	phone := networktest.Join(t, control, "phone")
	api.setNodes(nodeOf(t, control, "phone"))

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if err := phone.DeleteNetwork(ctx, memberURL); !isWord(err, "leave.delete_couldnt") {
		t.Errorf("deleting: %v", err)
	}
	if len(api.deletedNodes()) != 0 || len(api.deletedUsers()) != 0 {
		t.Errorf("deleted nodes %v and users %v, want none", api.deletedNodes(), api.deletedUsers())
	}
}

// A reported answer is kept with the person's note and their network, and
// nothing else.
func TestReportKept(t *testing.T) {
	control := nettest.People(t)
	kept := &reports{path: filepath.Join(t.TempDir(), "reports.jsonl")}
	_, memberURL := startServerKeeping(t, control, &fakeHeadscale{}, zitadel{}, keptDevices(t, nil), kept)
	phone := networktest.Join(t, control, "phone")

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if err := phone.SendReport(ctx, memberURL, network.Report{Answer: "Paris is in Italy.", Note: "wrong"}); err != nil {
		t.Fatal(err)
	}
	line, _ := os.ReadFile(kept.path)
	var got struct {
		Network int64
		network.Report
	}
	if err := json.Unmarshal(line, &got); err != nil || got.Answer != "Paris is in Italy." || got.Note != "wrong" || got.Network == 0 {
		t.Errorf("kept %s", line)
	}
}

// Reports go after 30 days, and with their account.
func TestReportsGo(t *testing.T) {
	kept := &reports{path: filepath.Join(t.TempDir(), "reports.jsonl")}
	old, _ := json.Marshal(report{Time: time.Now().AddDate(0, 0, -31), Network: 1, Report: network.Report{Answer: "old"}})
	_ = os.WriteFile(kept.path, append(old, '\n'), reportMode)
	for user, answer := range map[tailcfg.UserID]string{1: "mine", 2: "theirs"} {
		if err := kept.keep(user, network.Report{Answer: answer}); err != nil {
			t.Fatal(err)
		}
	}
	if err := kept.purge(); err != nil {
		t.Fatal(err)
	}
	if err := kept.forget(1); err != nil {
		t.Fatal(err)
	}
	left, _ := os.ReadFile(kept.path)
	if strings.Contains(string(left), "old") || strings.Contains(string(left), "mine") || !strings.Contains(string(left), "theirs") {
		t.Errorf("left %s", left)
	}
	if info, err := os.Stat(kept.path); err != nil || info.Mode().Perm() != reportMode {
		t.Errorf("the file's mode is %v, %v", info.Mode(), err)
	}
}

// nodeOf is the device called hostname in control, as Headscale lists it.
func nodeOf(t *testing.T, control *testcontrol.Server, hostname string) fakeNode {
	for _, n := range control.AllNodes() {
		if n.Hostinfo.Hostname() == hostname {
			return fakeNode{ID: fmt.Sprint(n.ID), GivenName: hostname, NodeKey: n.Key.String(), Online: true, user: fmt.Sprintf("person-%d", n.User)}
		}
	}
	t.Fatalf("no device %q in control", hostname)
	return fakeNode{}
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
func startServer(t *testing.T, control *testcontrol.Server, api *fakeHeadscale, signIns zitadel, devices *devices) (waitingURL, memberURL string) {
	return startServerKeeping(t, control, api, signIns, devices, &reports{path: filepath.Join(t.TempDir(), "reports.jsonl")})
}

// startServerKeeping is startServer keeping reports in kept.
func startServerKeeping(t *testing.T, control *testcontrol.Server, api *fakeHeadscale, signIns zitadel, devices *devices, kept *reports) (waitingURL, memberURL string) {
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
	s := newServer(headscale{url: headscaleAPI.URL, key: "key", client: headscaleAPI.Client(), devices: devices}, signIns, kept, whois)
	waiting, members := http.NewServeMux(), http.NewServeMux()
	s.waitingRoutes(waiting)
	s.memberRoutes(members)
	go func() { _ = http.Serve(listener, members) }()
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

// fakeZitadel deletes users by ID, as Zitadel's user API does.
type fakeZitadel struct {
	zitadel
	mu      sync.Mutex
	deleted []string
}

func startZitadel(t *testing.T) *fakeZitadel {
	f := &fakeZitadel{}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, found := strings.CutPrefix(r.URL.Path, "/v2/users/")
		if r.Method != http.MethodDelete || !found || r.Header.Get("Authorization") != "Bearer zitadel-token" {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if slices.Contains(f.deleted, id) {
			http.Error(w, `{"code":5,"message":"User could not be found"}`, http.StatusNotFound)
			return
		}
		f.deleted = append(f.deleted, id)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(api.Close)
	f.zitadel = zitadel{url: api.URL, token: "zitadel-token", client: api.Client()}
	return f
}

func (f *fakeZitadel) deletedUsers() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.deleted
}

// fakeHeadscale answers Headscale's user lookup, node list and deletion, and
// registration, signing the registered device in to control as the real one
// would. Each user is called "person-" and their ID, and with issuer, signed
// in with OIDC as their ID there too.
type fakeHeadscale struct {
	issuer  string
	control *testcontrol.Server
	mu      sync.Mutex
	nodes   []fakeNode
	user    string   // whom the last device was added to
	deleted []string // the IDs of the nodes deleted
	users   []string // the names of the users deleted
}

// fakeNode is a node as Headscale lists it, with its user.
type fakeNode struct {
	ID        string `json:"id"`
	GivenName string `json:"givenName"`
	NodeKey   string `json:"nodeKey"`
	Online    bool   `json:"online"`
	user      string
}

// twoWatchesAndAPhone are one person's nodes: two watches offline, both
// named "watch", and a phone online.
var twoWatchesAndAPhone = []fakeNode{
	{ID: "1", GivenName: "watch", user: "person-123"},
	{ID: "2", GivenName: "phone", Online: true, user: "person-123"},
	{ID: "3", GivenName: "watch", user: "person-123"},
}

func (f *fakeHeadscale) setNodes(nodes ...fakeNode) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nodes = nodes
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

func (f *fakeHeadscale) deletedUsers() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.users
}

// emptied reports whether every node of user was deleted, as Headscale
// deletes only a user with no nodes.
func (f *fakeHeadscale) emptied(user string) bool {
	return !slices.ContainsFunc(f.nodes, func(n fakeNode) bool { return n.user == user && !slices.Contains(f.deleted, n.ID) })
}

func (f *fakeHeadscale) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer key" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	id, deleting := strings.CutPrefix(r.URL.Path, "/api/v1/node/")
	userID, deletingUser := strings.CutPrefix(r.URL.Path, "/api/v1/user/")
	switch {
	case r.Method == http.MethodDelete && deletingUser && f.emptied("person-"+userID):
		f.users = append(f.users, "person-"+userID)
		_, _ = w.Write([]byte(`{}`))
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user":
		id := r.URL.Query().Get("id")
		providerID := ""
		if f.issuer != "" {
			providerID = f.issuer + "/" + id
		}
		fmt.Fprintf(w, `{"users":[{"id":%q,"name":"person-%s","providerId":%q}]}`, id, id, providerID)
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/node":
		user := r.URL.Query().Get("user")
		mine := slices.DeleteFunc(slices.Clone(f.nodes), func(n fakeNode) bool { return n.user != user })
		_ = json.NewEncoder(w).Encode(map[string][]fakeNode{"nodes": mine})
	case r.Method == http.MethodDelete && deleting && slices.ContainsFunc(f.nodes, func(n fakeNode) bool { return n.ID == id }):
		f.deleted = append(f.deleted, id)
		_, _ = w.Write([]byte(`{}`))
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/register":
		var asked struct{ User, AuthID string }
		_ = json.NewDecoder(r.Body).Decode(&asked)
		f.user = asked.User
		if f.control != nil {
			f.control.CompleteAuth("/auth/" + asked.AuthID)
		}
		fmt.Fprintf(w, `{"node":{"id":%q}}`, addedNode)
	default:
		http.NotFound(w, r)
	}
}
