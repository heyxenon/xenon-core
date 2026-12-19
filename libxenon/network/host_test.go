package network

import "testing"

// Calls for another xenon app of this device are turned away, whether it was
// found on the loopback or tells this host; calls for any other device are
// not, also when a host isn't known.
func TestForBeside(t *testing.T) {
	n := &Node{Name: "phone-side", table: table{
		states: map[string]State{"phone-side": {Host: "phone"}},
		beside: map[string]bool{"phone-found": true},
	}}
	for _, c := range []struct {
		about  string
		caller string
		o      Origin
		want   bool
	}{
		{"a Mac", "mac", Origin{Node: "mac", Host: "mac"}, false},
		{"a TV", "tv", Origin{Node: "tv", Host: "tv"}, false},
		{"a watch, which tells no host", "watch", Origin{Node: "watch"}, false},
		{"an older version, which sends no origin", "old", Origin{Node: "old"}, false},
		{"its own agent, back through a keyboard", "mac", Origin{Node: "phone-side", Host: "phone"}, false},
		{"an app that tells this host", "phone-store", Origin{Node: "phone-store", Host: "phone"}, true},
		{"an app found on the loopback, before hosts agree", "phone-found", Origin{Node: "phone-found"}, true},
		{"a Mac, for an app beside", "mac", Origin{Node: "phone-found"}, true},
		{"a Mac claiming to be this app, from one beside", "phone-found", Origin{Node: "phone-side"}, true},
	} {
		if got := n.forBeside(c.caller, c.o); got != c.want {
			t.Errorf("%s: got %v, want %v", c.about, got, c.want)
		}
	}

	// Two xenon apps on one desktop turn each other away; until this one
	// knows its own host, only the loopback tells.
	desktop := &Node{Name: "pc", table: table{states: map[string]State{"pc": {}}, beside: map[string]bool{}}}
	if desktop.forBeside("pc-2", Origin{Node: "pc-2", Host: "pc"}) {
		t.Error("an unknown own host refused another device")
	}
	desktop.besideIs("pc-2")
	if !desktop.forBeside("pc-2", Origin{Node: "pc-2", Host: "pc"}) {
		t.Error("the other app on the desktop was served")
	}
}
