package control

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/network/networktest"
)

// A controller presses on a device that presses on itself, over the network
// on a control server inside the test: the input arrives through the socket,
// a second controller is turned away while the first holds it, and letting go
// releases everything and frees it.
func TestControl(t *testing.T) {
	control := networktest.Control(t)
	pressed := make(chan Input, 10)
	target := networktest.Join(t, control, "target")
	buddy := pressingOn(t, target, func(in Input) error {
		if in != (Input{}) { // an empty one only checks it can press
			pressed <- in
		}
		return nil
	})
	serveOn(t, target, buddy)
	target.SetState(func(s *network.State) { s.Presses = true })
	ended := make(chan string, 1)
	firstNode := networktest.Join(t, control, "first")
	first := controller(t, firstNode, func(device string) { ended <- device })
	second := controller(t, networktest.Join(t, control, "second"), func(string) {})

	if err := first.Control(context.Background(), "target"); err != nil {
		t.Fatal(err)
	}
	if err := first.Press(context.Background(), "target", Input{Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if in := take(t, pressed, "the typing"); in.Text != "hi" {
		t.Fatalf("the target pressed %+v", in)
	}
	if by := target.StateOf("target").ControlledBy; by != "first" {
		t.Fatalf("the target says %q controls it", by)
	}
	// Refused by the target, or already by what it told: either way it waits.
	if err := second.Control(context.Background(), "target"); err == nil {
		t.Fatal("a second controller got control while the first held it")
	}
	resp, err := firstNode.HTTPClient().Get(firstNode.URL("target", "/press/stranger"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("pressing on a device the target isn't paired with got %s", resp.Status)
	}

	first.Release("target")
	if in := take(t, pressed, "the release"); !in.Release {
		t.Fatalf("the target pressed %+v", in)
	}
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the controller never heard control end")
	}
	for deadline := time.Now().Add(5 * time.Second); target.StateOf("target").ControlledBy != ""; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the target still says it is controlled")
		}
	}
}

// Another device takes control with no one asked, and the person at the
// target can end it from there.
func TestControlStartsAtOnceAndStopsFromTheTarget(t *testing.T) {
	control := networktest.Control(t)
	node := networktest.Join(t, control, "target")
	target := pressingOn(t, node, func(Input) error { return nil })
	serveOn(t, node, target)
	node.SetState(func(s *network.State) { s.Presses = true })
	ended := make(chan string, 1)
	first := controller(t, networktest.Join(t, control, "first"), func(device string) { ended <- device })

	if err := first.Control(context.Background(), "target"); err != nil {
		t.Fatal(err)
	}
	target.StopControl()
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the controller never heard control end")
	}
	for deadline := time.Now().Add(20 * time.Second); first.node.StateOf("target").ControlledBy != ""; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the controller still hears the target is controlled")
		}
	}
}

// A device presses on itself with no socket, as its own controller, and holds
// itself against others while it does.
func TestControlItself(t *testing.T) {
	phone := networktest.Join(t, networktest.Control(t), "phone")
	pressed := make(chan Input, 10)
	buddy, err := NewBuddy(phone, t.TempDir(), nil, func(in Input) error { pressed <- in; return nil })
	if err != nil {
		t.Fatal(err)
	}
	phone.SetState(func(s *network.State) { s.Presses = true })
	ended := make(chan string, 1)
	itself := NewController(phone, buddy, func(device string) { ended <- device })

	if err := itself.Control(context.Background(), "phone"); err != nil {
		t.Fatal(err)
	}
	if by := phone.StateOf("phone").ControlledBy; by != "phone" {
		t.Fatalf("the phone says %q controls it", by)
	}
	if err := itself.Press(context.Background(), "phone", Input{Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	take(t, pressed, "the check")
	if in := take(t, pressed, "the typing"); in.Text != "hi" {
		t.Fatalf("the phone pressed %+v", in)
	}
	itself.Release("phone")
	if in := take(t, pressed, "the release"); !in.Release {
		t.Fatalf("the phone pressed %+v", in)
	}
	if <-ended; phone.StateOf("phone").ControlledBy != "" {
		t.Fatal("the phone still says it is controlled")
	}
}

// A target that says it presses on itself but can't, as when its
// accessibility went off unseen, is pressed on through its buddy instead.
func TestControlFallsBackToBuddy(t *testing.T) {
	control := networktest.Control(t)
	target := networktest.Join(t, control, "target")
	off := pressingOn(t, target, func(Input) error { return errors.New("off") })
	serveOn(t, target, off)
	target.SetState(func(s *network.State) { s.Presses = true })
	helper := networktest.Join(t, control, "helper")
	radioed := make(chan string, 100)
	buddy, err := NewBuddy(helper, t.TempDir(), func(op Op) error { radioed <- op.Do; return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	serveOn(t, helper, buddy)
	helper.SetState(func(s *network.State) { s.Buddy = true })
	if err := buddy.Pair(context.Background(), "target", "Target", ""); err != nil {
		t.Fatal(err)
	}
	<-radioed // the pairing
	first := controller(t, networktest.Join(t, control, "first"), func(string) {})
	for deadline := time.Now().Add(20 * time.Second); len(first.node.StateOf("helper").BuddyFor) == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the controller never heard of the buddy")
		}
	}

	if err := first.Control(context.Background(), "target"); err != nil {
		t.Fatal(err)
	}
	if by := helper.StateOf("helper").ControlledBy; by != "first" {
		t.Fatalf("the buddy says %q controls it", by)
	}
	if do := <-radioed; do != "link" {
		t.Fatalf("the buddy's radio was asked to %s first", do)
	}
}

// A buddy pressing nothing for idleLink unlinks, so the target has its own
// keyboard back, and the next press links again.
func TestIdleUnlinks(t *testing.T) {
	defer func(was time.Duration) { idleLink = was }(idleLink)
	idleLink = 50 * time.Millisecond
	radioed := make(chan string, 100)
	mac, _ := buddyFor(t, "iphone", func(op Op) error { radioed <- op.Do; return nil })

	if err := mac.Control(context.Background(), "iphone"); err != nil {
		t.Fatal(err)
	}
	// The state, not the radio: it clears only after the radio's unlink returns.
	for deadline := time.Now().Add(20 * time.Second); mac.node.StateOf("mac").LinkedTo != ""; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the buddy never unlinked")
		}
	}
	for do := ""; do != "unlink"; do = <-radioed {
	}
	if by := mac.node.StateOf("mac").ControlledBy; by != "mac" {
		t.Fatalf("the buddy says %q controls it", by)
	}
	if err := mac.Press(context.Background(), "iphone", Input{Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	// The radio, not the state: typing outlasts idleLink, so it may unlink again first.
	if do := <-radioed; do != "link" {
		t.Fatalf("the buddy's radio was asked to %s after unlinking", do)
	}
}

// Closing lets go of everything: the controller ends control, and the buddy
// unlinks and is free.
func TestCloseLetsGo(t *testing.T) {
	radioed := make(chan string, 100)
	mac, ended := buddyFor(t, "iphone", func(op Op) error { radioed <- op.Do; return nil })
	if err := mac.Control(context.Background(), "iphone"); err != nil {
		t.Fatal(err)
	}
	mac.Close()
	if err := mac.buddy.Close(); err != nil {
		t.Fatal(err)
	}
	if target := <-ended; target != "iphone" {
		t.Fatalf("control of %q ended", target)
	}
	if s := mac.node.StateOf("mac"); s.LinkedTo != "" || s.ControlledBy != "" {
		t.Fatalf("the buddy still says it is linked to %q and controlled by %q", s.LinkedTo, s.ControlledBy)
	}
	for do := ""; do != "unlink"; do = <-radioed {
	}
}

// A buddy pressing as its own controller whose Bluetooth goes off mid-control
// lets go: it is no longer linked or controlled, and the controller hears the
// end.
func TestBluetoothOffEnds(t *testing.T) {
	var off atomic.Bool
	mac, ended := buddyFor(t, "iphone", func(op Op) error {
		if off.Load() {
			return errors.New("Bluetooth is off")
		}
		return nil
	})
	if err := mac.Control(context.Background(), "iphone"); err != nil {
		t.Fatal(err)
	}
	off.Store(true)
	if err := mac.Press(context.Background(), "iphone", Input{Text: "hi"}); err == nil {
		t.Fatal("a press with Bluetooth off went through")
	}
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the controller never heard control end")
	}
	if s := mac.node.StateOf("mac"); s.LinkedTo != "" || s.ControlledBy != "" {
		t.Fatalf("the buddy still says it is linked to %q and controlled by %q", s.LinkedTo, s.ControlledBy)
	}
}

// buddyFor is a device "mac" paired as target's buddy, pressing through radio
// as its own controller, and what hears its control end.
func buddyFor(t *testing.T, target string, radio func(Op) error) (*Controller, chan string) {
	mac := networktest.Join(t, networktest.Control(t), "mac")
	buddy, err := NewBuddy(mac, t.TempDir(), radio, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := buddy.paired(target, "iPhone", network.IOS); err != nil {
		t.Fatal(err)
	}
	ended := make(chan string, 1)
	return NewController(mac, buddy, func(device string) { ended <- device }), ended
}

// A device asks another to be its buddy, with no Bluetooth name, and later
// to forget it: the buddy's radio pairs and forgets, and its state says whom
// it is the buddy of.
func TestAskBuddy(t *testing.T) {
	control := networktest.Control(t)
	helper := networktest.Join(t, control, "helper")
	radioed := make(chan Op, 10)
	buddy, err := NewBuddy(helper, t.TempDir(), func(op Op) error { radioed <- op; return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	serveOn(t, helper, buddy)
	phone := networktest.Join(t, control, "phone")

	if err := phone.Call(context.Background(), "helper", "POST", "/pair/phone", "", nil); err != nil {
		t.Fatal(err)
	}
	if op := <-radioed; op.Do != "pair" || op.Name != "phone" { // the device it takes goes by its network name
		t.Fatalf("the buddy's radio was asked to %s %q", op.Do, op.Name)
	}
	if got := helper.StateOf("helper").BuddyFor; len(got) != 1 || got[0] != "phone" {
		t.Fatalf("the buddy says it is the buddy of %v", got)
	}
	if err := phone.Call(context.Background(), "helper", "POST", "/forget/phone", nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := helper.StateOf("helper").BuddyFor; got != nil {
		t.Fatalf("the buddy still says it is the buddy of %v", got)
	}
	if err := phone.Call(context.Background(), "helper", "POST", "/forget/phone", nil, nil); err == nil {
		t.Fatal("the buddy forgot a device it isn't paired with")
	}
}

// controller is node's controller once it knows the target presses on itself.
func controller(t *testing.T, node *network.Node, ended func(string)) *Controller {
	routes := http.NewServeMux()
	node.Routes(routes)
	if err := node.Serve(routes); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); !node.StateOf("target").Presses; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s never heard the target presses on itself", node.Name)
		}
	}
	buddy, err := NewBuddy(node, t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return NewController(node, buddy, ended)
}

// pressingOn is node's buddy pressing on itself with self.
func pressingOn(t *testing.T, node *network.Node, self func(Input) error) *Buddy {
	b, err := NewBuddy(node, t.TempDir(), nil, self)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func take(t *testing.T, pressed chan Input, what string) Input {
	select {
	case in := <-pressed:
		return in
	case <-time.After(20 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		return Input{}
	}
}

// serveOn has node answer the other devices with b's routes.
func serveOn(t *testing.T, node *network.Node, b *Buddy) {
	routes := http.NewServeMux()
	node.Routes(routes)
	b.Routes(routes)
	if err := node.Serve(routes); err != nil {
		t.Fatal(err)
	}
}

// A keyboard signs each ring with its pairing's secret, which the paired
// device, and no other, fetches from it.
func TestBell(t *testing.T) {
	control := networktest.Control(t)
	helper := networktest.Join(t, control, "helper")
	radioed := make(chan Op, 10)
	buddy, err := NewBuddy(helper, t.TempDir(), func(op Op) error { radioed <- op; return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	serveOn(t, helper, buddy)
	phone := networktest.Join(t, control, "phone")
	stranger := networktest.Join(t, control, "stranger")
	if err := phone.Call(context.Background(), "helper", "POST", "/pair/phone", "", nil); err != nil {
		t.Fatal(err)
	}
	<-radioed // the pairing

	var secret []byte
	if err := phone.Call(context.Background(), "helper", "GET", "/bell/phone", nil, &secret); err != nil || len(secret) != 32 {
		t.Fatalf("the phone got secret %x, %v", secret, err)
	}
	if err := stranger.Call(context.Background(), "helper", "GET", "/bell/phone", nil, &secret); err == nil {
		t.Fatal("another device got the phone's doorbell secret")
	}
	phoneBuddy, err := NewBuddy(phone, t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	serveOn(t, phone, phoneBuddy)
	helper.SetState(func(s *network.State) { s.Doorbell = true })
	kept := keptSecrets{}
	for deadline := time.Now().Add(20 * time.Second); !slices.Contains(phone.StateOf("helper").BuddyFor, "phone"); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the phone never heard the helper is its keyboard")
		}
	}
	peers, _ := phone.Peers(context.Background())
	if err := phoneBuddy.LearnBells(context.Background(), peers, kept); err != nil || !strings.Contains(kept[doorbells], base64.StdEncoding.EncodeToString(secret)) {
		t.Fatalf("the phone kept %q, %v", kept[doorbells], err)
	}
	// A keyboard not heard from tells nothing, and its secret stays.
	if err := phoneBuddy.LearnBells(context.Background(), nil, kept); err != nil || !strings.Contains(kept[doorbells], "helper") {
		t.Fatalf("with the helper not heard from, the phone kept %q, %v", kept[doorbells], err)
	}
	if err := buddy.Ring(context.Background(), "phone", ""); err != nil {
		t.Fatal(err)
	}
	ring := <-radioed
	var number int64
	var signature string
	fmt.Sscanf(ring.Bell, "%d %s", &number, &signature)
	if ring.Device != "phone" || signature != sign(secret, "ring", "phone", number) || ring.Answer != sign(secret, "answer", "phone", number) {
		t.Fatalf("the ring %q, answering %q, isn't signed with the phone's secret", ring.Bell, ring.Answer)
	}
}

// keptSecrets is an app's secrets, in memory.
type keptSecrets map[string]string

func (k keptSecrets) Secret(name string) (string, error) { return k[name], nil }

func (k keptSecrets) SetSecret(name, secret string) error {
	k[name] = secret
	return nil
}

// A pairing made without a platform learns it from the peer's state.
func TestLearnPlatforms(t *testing.T) {
	buddy, err := NewBuddy(networktest.Join(t, networktest.Control(t), "mac"), t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := buddy.paired("iphone", "iPhone", ""); err != nil {
		t.Fatal(err)
	}
	buddy.LearnPlatforms([]network.Peer{{Name: "iphone", State: network.State{Platform: network.IOS}}})
	if got := buddy.platformOf("iphone"); got != network.IOS {
		t.Fatalf("platform %q, want ios", got)
	}
}
