package control

import (
	"reflect"
	"testing"

	"github.com/heyxenon/xenon-core/libxenon/network"
)

// Each device sees its pairings from both sides: an iPhone its buddies, a
// buddy its iPhones, with who is controlling through each now; an offline
// peer shows only through the buddy's own pairings, and a keyboard the
// iPhone stopped shows stopped, online or not.
func TestViewOf(t *testing.T) {
	s26 := network.State{Buddy: true, BuddyFor: []string{"iphone"}, LinkedTo: "iphone", ControlledBy: "mac"}
	pc := network.State{Buddy: true, BuddyFor: []string{"ipad", "iphone"}}
	peers := []network.Peer{
		{Name: "ipad"},
		{Name: "iphone", Online: true},
		{Name: "pc", Online: true, State: pc},
		{Name: "s26", Online: true, State: s26},
	}
	if got, want := ViewOf("iphone", network.State{StoppedFor: []string{"pc", "pixel"}}, peers), (View{Controlling: []Row{
		{Device: "pc", Online: true, Stopped: true},
		{Device: "s26", Online: true, Busy: "mac"},
		{Device: "pixel", Stopped: true},
	}}); !reflect.DeepEqual(got, want) {
		t.Errorf("the iPhone sees %+v, want %+v", got, want)
	}
	if got, want := ViewOf("pc", pc, peers), (View{Controlled: []Row{
		{Device: "ipad"},
		{Device: "iphone", Online: true},
	}}); !reflect.DeepEqual(got, want) {
		t.Errorf("the pc sees %+v, want %+v", got, want)
	}
}
