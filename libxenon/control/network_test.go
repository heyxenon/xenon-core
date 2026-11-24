package control

import (
	"context"
	"net/http"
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
	buddy, err := NewBuddy(target, t.TempDir(), nil, func(in Input) error { pressed <- in; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := target.Serve(buddy.Routes()); err != nil {
		t.Fatal(err)
	}
	target.SetState(func(s *network.State) { s.Presses = true })
	ended := make(chan string, 1)
	first := controller(t, networktest.Join(t, control, "first"), func(device string) { ended <- device })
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
	if err := second.Control(context.Background(), "target"); err == nil || err.Error() != "Another device is pressing here now." {
		t.Fatalf("a second controller was told %v while the first held it", err)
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

// controller is node's controller once it knows the target presses on itself.
func controller(t *testing.T, node *network.Node, ended func(string)) *Controller {
	if err := node.Serve(http.NotFoundHandler()); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); !node.StateOf("target").Presses; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s never heard the target presses on itself", node.Name)
		}
	}
	return NewController(node, ended)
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
