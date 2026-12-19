package network

import (
	"context"
	"errors"
	"testing"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

// The two rules: a store build's agent never acts on its own host, also
// through a device it asks, and nothing acts on a device for a caller on
// that device's host; each refuses when it can't tell.
func TestMayAct(t *testing.T) {
	store := Origin{Host: "phone", Store: true}
	full := Origin{Host: "phone"}
	for _, c := range []struct {
		about  string
		o      Origin
		remote bool
		here   bool
		host   string
		want   string
	}{
		{"a store agent on its own device", store, false, true, "phone", "control.own_device"},
		{"a store agent on another app of its phone", store, false, false, "phone", "control.own_device"},
		{"a store agent, through a keyboard, on its phone", store, true, false, "phone", "control.own_device"},
		{"a store agent on another device", store, false, false, "mac", ""},
		{"a store agent on a device it can't place", store, false, false, "", "control.cant_tell_device"},
		{"a store agent that can't place itself", Origin{Store: true}, false, false, "mac", "control.cant_tell_device"},
		{"a full agent on its own phone", full, false, true, "phone", ""},
		{"a full agent, through a keyboard, on its phone", full, true, false, "phone", ""},
		{"a caller from this device's host", full, true, true, "phone", "control.caller_beside"},
		{"a caller that can't be placed", Origin{}, true, true, "phone", "control.caller_beside"},
		{"a caller while this device can't place itself", Origin{Host: "mac"}, true, true, "", "control.caller_beside"},
		{"a caller from another host", Origin{Host: "mac"}, true, true, "phone", ""},
	} {
		err := mayAct(c.o, c.remote, c.here, c.host, "phone")
		if got := wordOf(err); got != c.want {
			t.Errorf("%s: got %q, want %q", c.about, got, c.want)
		}
	}
}

// A device known by a name it no longer answers to, once its link closed,
// is still told by its host, so a store agent can't reach its own phone
// through a stale name.
func TestStaleNameKeepsItsHost(t *testing.T) {
	n := &Node{Name: "phone-1", table: table{
		states:       map[string]State{"phone-1": {Host: "phone", Store: true}},
		hosts:        map[string]string{"phone-1": "phone"},
		stateArrived: make(chan struct{}, 1),
		changed:      make(chan struct{}),
	}}
	n.hearState("phone", []byte(`{"host":"phone"}`))
	n.table.mu.Lock()
	n.forgetState("phone")
	n.table.mu.Unlock()

	if got := wordOf(n.MayAct(context.Background(), "phone")); got != "control.own_device" {
		t.Errorf("the stale name gave %q", got)
	}
	if got := wordOf(n.MayAct(context.Background(), "phone-1")); got != "control.own_device" {
		t.Errorf("its own name gave %q", got)
	}
	if got := wordOf(n.MayAct(context.Background(), "tv")); got != "control.cant_tell_device" {
		t.Errorf("a device never seen gave %q", got)
	}
}

func wordOf(err error) string {
	var w *words.Word
	if errors.As(err, &w) {
		return w.Key
	}
	if err != nil {
		return err.Error()
	}
	return ""
}
