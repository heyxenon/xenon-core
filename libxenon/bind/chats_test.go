package bind

import (
	"testing"

	"github.com/heyxenon/xenon-core/libxenon/internal/nettest"
)

// Leaving ends the device as a removal does, so the app starts again once,
// on "removed".
func TestLeaveEndsAsRemoved(t *testing.T) {
	phone := join(t, nettest.Control(t), device{Hostname: "phone"})
	if _, err := phone.Call("leave", `{"anyway":true}`); err != nil {
		t.Fatal(err)
	}
	if !heard(phone.host.(*member), "removed") {
		t.Fatal("the app never heard removed after leaving")
	}
}
