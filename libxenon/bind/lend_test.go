package bind

import (
	"testing"

	"github.com/heyxenon/xenon-core/libxenon/network"
)

// A borrowed model's agent is built again once its lender says its window,
// and only then.
func TestBorrowedFollowsTheLendersWindow(t *testing.T) {
	x, _, _ := onThisDevice(t)
	call(t, x, "model", `{"provider":"device:laptop","name":"stand-in:Q4_0"}`)
	agent := func() any { x.mu.Lock(); defer x.mu.Unlock(); return x.agent }
	window := func() int { x.mu.Lock(); defer x.mu.Unlock(); return x.borrowedWindow }
	if window() != borrowWindow {
		t.Fatalf("built with a window of %d before the lender said, want %d", window(), borrowWindow)
	}
	lends := func(model string, window int) []network.Peer {
		return []network.Peer{{Name: "laptop", Online: true, State: network.State{Platform: network.Linux, Lends: network.Lent{Model: model, State: "ready", Window: window}}}}
	}
	before := agent()
	x.followWindow(lends("other:Q4_0", 32768))
	x.followWindow(lends("stand-in:Q4_0", borrowWindow))
	if agent() != before {
		t.Fatal("the agent was built again without a new window for its model")
	}
	x.followWindow(lends("stand-in:Q4_0", 32768))
	if agent() == before || window() != 32768 {
		t.Fatalf("after the lender said 32768, the window is %d", window())
	}
}
