package screen

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"tailscale.com/tstest/integration/testcontrol"

	"github.com/heyxenon/xenon/libxenon/network/networktest"
)

// One device shares its screen and another watches it over the network, on a
// control server inside the test: the watcher gets the frames the sharer's
// app encodes, the sharer's app hears who watches, and the sharer stops
// encoding once nobody watches.
func TestShareAndWatch(t *testing.T) {
	idleShare = 100 * time.Millisecond
	control := networktest.Control(t)
	told := make(chan news, 10)
	sharer := start(t, control, "sharer", func(topic string, v any) { told <- news{topic, v} }, nil)
	frames := make(chan []byte, 10)
	watcher := start(t, control, "watcher", func(string, any) {}, func(_ string, frame []byte) { frames <- frame })

	sharer.Share(true)
	if err := watcher.Watch(context.Background(), "sharer"); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(waitFor(t, told, "watchers")); got != "map[devices:[watcher]]" {
		t.Fatalf("the sharer's app heard watchers %s", got)
	}
	if got := fmt.Sprint(waitFor(t, told, "encode")); got != "map[on:true]" {
		t.Fatalf("the sharer's app heard encode %s", got)
	}
	idr := []byte{0, 0, 0, 1, 0x65, 0x88, 0x84, 0x21, 0xa0}
	timeout := time.After(20 * time.Second)
	for micros := int64(0); ; micros += 33_000 {
		sharer.Frame(idr, micros)
		select {
		case frame := <-frames:
			if !bytes.Contains(frame, idr[4:]) {
				t.Fatalf("the watcher got %x", frame)
			}
			sharer.StopShowing()
			if got := fmt.Sprint(waitFor(t, told, "watchers")); got != "map[devices:[]]" {
				t.Fatalf("after stopping, the sharer's app heard watchers %s", got)
			}
			if got := fmt.Sprint(waitFor(t, told, "encode")); got != "map[on:false]" {
				t.Fatalf("after stopping, the sharer's app heard encode %s", got)
			}
			return
		case <-timeout:
			t.Fatal("the watcher never got a frame")
		case <-time.After(33 * time.Millisecond):
		}
	}
}

// Watching a device whose sharing is off is refused at once, and its app
// hears nothing of it.
func TestWatchRefusedWhenNotSharing(t *testing.T) {
	control := networktest.Control(t)
	told := make(chan string, 10)
	start(t, control, "sharer", func(topic string, v any) { told <- topic }, nil)
	watcher := start(t, control, "watcher", func(string, any) {}, func(string, []byte) {})

	err := watcher.Watch(context.Background(), "sharer")
	if err == nil || err.Error() != "Screen sharing is off on sharer. Turn it on there." {
		t.Fatalf("the watch was told %v", err)
	}
	select {
	case topic := <-told:
		t.Fatalf("the sharer's app was told %q", topic)
	default:
	}
}

func start(t *testing.T, control *testcontrol.Server, hostname string, told func(string, any), shown func(string, []byte)) *Screen {
	node := networktest.Join(t, control, hostname)
	s, err := New(node, told, shown)
	if err != nil {
		t.Fatal(err)
	}
	routes := http.NewServeMux()
	s.Routes(routes)
	if err := node.Serve(routes); err != nil {
		t.Fatal(err)
	}
	return s
}

// news is one event the app was told.
type news struct {
	topic string
	v     any
}

// waitFor waits for the app to be told topic, passing over other topics,
// and returns what it was told.
func waitFor(t *testing.T, told chan news, topic string) any {
	timeout := time.After(20 * time.Second)
	for {
		select {
		case n := <-told:
			if n.topic == topic {
				return n.v
			}
		case <-timeout:
			t.Fatalf("timed out waiting for %q", topic)
			return nil
		}
	}
}

// whole tells a key frame from a frame that needs the one before it.
func TestWhole(t *testing.T) {
	for frame, want := range map[string]bool{
		"\x00\x00\x00\x01\x67\x42\x00\x00\x00\x01\x68\xce\x00\x00\x00\x01\x65\x88": true, // SPS, PPS, key frame
		"\x00\x00\x00\x01\x41\x9a\x02":                                             false,
	} {
		if whole([]byte(frame)) != want {
			t.Fatalf("whole(%x) is %v", frame, !want)
		}
	}
}
