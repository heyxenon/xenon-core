package bind

import (
	"testing"

	"github.com/heyxenon/xenon-core/libxenon/internal/nettest"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// When share_screen can't take control of the device it shows, the app
// hears "released" with why, since it opened the watch expecting control.
func TestToolControlThatFailsIsReleased(t *testing.T) {
	control := nettest.Control(t)
	mac := join(t, control, device{Hostname: "mac", State: network.State{Platform: network.MacOS}})
	if err := mac.controlFor(t.Context(), "tv"); err == nil {
		t.Fatal("the mac took control of a tv nothing can press on")
	}
	m := mac.host.(*member)
	got, _ := m.told.Load("released")
	if got != `{"target":"tv","why":"{\"word\":\"control.cant_press\",\"args\":{\"device\":\"tv\"}}"}` {
		t.Errorf("the app was told %v", got)
	}
}
