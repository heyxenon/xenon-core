package control

import (
	"reflect"
	"testing"

	"github.com/heyxenon/xenon/libxenon/network"
)

// Each device sees who presses on it and on whom it presses: an iPhone its
// buddies and the buddies it could have, a buddy its iPhones and the iPhones
// it could be the keyboard of, with who is controlling through it now; a Mac,
// which can be no iPhone's keyboard, sees why. A Windows buddy is offered to
// Android phones and computers, never to an iPhone or iPad.
func TestViewOf(t *testing.T) {
	iphone := network.State{Platform: network.IOS}
	s26 := network.State{Platform: network.Android, Buddy: true, BuddyFor: []string{"iphone"}, LinkedTo: "iphone", ControlledBy: "mac"}
	mac := network.State{Platform: network.MacOS}
	ipad := network.State{Platform: network.IPadOS}
	pc := network.State{Platform: network.Windows, Buddy: true, Presses: true}
	pixel := network.State{Platform: network.Android}
	peers := func(all map[string]network.State, online ...string) []network.Peer {
		var list []network.Peer
		for _, name := range online {
			list = append(list, network.Peer{Name: name, Online: true, State: all[name]})
		}
		return list
	}
	all := map[string]network.State{"iphone": iphone, "s26": s26, "mac": mac, "ipad": ipad, "pc": pc, "pixel": pixel}

	for _, c := range []struct {
		me   string
		want View
	}{
		{"iphone", View{Controlling: []Row{
			{Device: "s26", Online: true, Paired: true, Busy: "mac"},
		}}},
		{"mac", View{Hint: macNoKeyboard}},
		{"s26", View{Controlling: []Row{{Device: "pc", Online: true}}, Controlled: []Row{
			{Device: "ipad", Online: true},
			{Device: "iphone", Online: true, Paired: true, Busy: "mac"},
			{Device: "pc", Online: true},
			{Device: "pixel", Online: true},
		}}},
		{"pc", View{Controlling: []Row{{Device: "s26", Online: true}}, Controlled: []Row{{Device: "pixel", Online: true}, {Device: "s26", Online: true}}}},
		{"pixel", View{Controlling: []Row{{Device: "pc", Online: true}, {Device: "s26", Online: true}}}},
		{"ipad", View{Controlling: []Row{{Device: "s26", Online: true}}, Hint: "Pair at least one."}},
	} {
		var others []string
		for _, name := range []string{"ipad", "iphone", "mac", "pc", "pixel", "s26"} {
			if name != c.me {
				others = append(others, name)
			}
		}
		if got := ViewOf(c.me, all[c.me], peers(all, others...)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s sees %+v, want %+v", c.me, got, c.want)
		}
	}
}
