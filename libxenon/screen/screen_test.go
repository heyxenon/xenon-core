package screen

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"tailscale.com/tstest/integration/testcontrol"

	"github.com/heyxenon/xenon/libxenon/network"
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
	sharer, _ := start(t, control, "sharer", func(topic string, v any) { told <- news{topic, v} }, nil)
	frames := make(chan []byte, 10)
	watcher, _ := start(t, control, "watcher", func(string, any) {}, func(_ string, frame []byte) { frames <- frame })

	if err := watcher.Watch(context.Background(), "sharer", 1920); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(waitFor(t, told, "watchers")); got != "map[devices:[watcher]]" {
		t.Fatalf("the sharer's app heard watchers %s", got)
	}
	if got := waitFor(t, told, "encode"); got != (encoding{On: true, Bitrate: startBitrate, Size: 1920}) {
		t.Fatalf("the sharer's app heard encode %+v", got)
	}
	picture := []byte{0x65, 0x88, 0x84, 0x21, 0xa0}
	key := append([]byte{0, 0, 0, 1, 0x67, 0x42, 0xc0, 0x1f, 0, 0, 0, 1, 0x68, 0xce, 0x3c, 0x80, 0, 0, 0, 1}, picture...) // SPS, PPS, key frame
	timeout := time.After(20 * time.Second)
	for micros := int64(0); ; micros += 33_000 {
		sharer.Frame(key, micros)
		select {
		case frame := <-frames:
			if !bytes.Contains(frame, picture) {
				t.Fatalf("the watcher got %x", frame)
			}
			sharer.StopShowing()
			if got := fmt.Sprint(waitFor(t, told, "watchers")); got != "map[devices:[]]" {
				t.Fatalf("after stopping, the sharer's app heard watchers %s", got)
			}
			if got := waitFor(t, told, "encode"); got != (encoding{}) {
				t.Fatalf("after stopping, the sharer's app heard encode %+v", got)
			}
			return
		case <-timeout:
			t.Fatal("the watcher never got a frame")
		case <-time.After(33 * time.Millisecond):
		}
	}
}

// A watcher that drops off the network without a word, as when its app is
// killed, stops counting within seconds, so the sharer stops capturing; its
// own app hears that the sharer stopped answering.
func TestWatcherDropsOff(t *testing.T) {
	control := networktest.Control(t)
	told := make(chan news, 10)
	start(t, control, "sharer", func(topic string, v any) { told <- news{topic, v} }, nil)
	watcherTold := make(chan news, 10)
	watcher, node := start(t, control, "watcher", func(topic string, v any) { watcherTold <- news{topic, v} }, func(string, []byte) {})
	if err := watcher.Watch(context.Background(), "sharer", 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, told, "watchers")
	node.Close() // its connection stays open, unheard
	if got := fmt.Sprint(waitFor(t, told, "watchers")); got != "map[devices:[]]" {
		t.Fatalf("after the watcher dropped off, the sharer's app heard watchers %s", got)
	}
	want := `map[device:sharer error:{"word":"watching.not_answering","args":{"device":"sharer"}}]`
	if got := fmt.Sprint(waitFor(t, watcherTold, "unwatched")); got != want {
		t.Fatalf("the watcher's app heard unwatched %s", got)
	}
}

// A watcher of a still screen sees it at once and sees its latest change,
// though the sharer's app sends a frame only when the screen changes or when
// asked for a key frame.
func TestStillScreen(t *testing.T) {
	control := networktest.Control(t)
	asked := make(chan struct{}, 10)
	sharer, _ := start(t, control, "sharer", func(topic string, _ any) {
		if topic == "keyframe" {
			asked <- struct{}{}
		}
	}, nil)
	frames := make(chan []byte, 10)
	watcher, _ := start(t, control, "watcher", func(string, any) {}, func(_ string, frame []byte) { frames <- frame })
	if err := watcher.Watch(context.Background(), "sharer", 0); err != nil {
		t.Fatal(err)
	}
	micros := int64(0)
	send := func(last byte) {
		micros += 33_000
		sharer.Frame([]byte{0, 0, 0, 1, 0x67, 0x42, 0xc0, 0x1f, 0, 0, 0, 1, 0x68, 0xce, 0x3c, 0x80, 0, 0, 0, 1, 0x65, 0x88, 0x84, 0x21, last}, micros) // SPS, PPS, key frame
	}
	timeout := time.After(20 * time.Second)
	for shown := false; !shown; {
		select {
		case <-asked:
			send(0xa0)
		case <-frames:
			shown = true
		case <-timeout:
			t.Fatal("the watcher never saw the still screen")
		}
	}
	send(0xa1) // the screen changes once, then stays still
	timeout = time.After(2 * time.Second)
	for {
		select {
		case <-asked:
		case frame := <-frames:
			if frame[len(frame)-1] == 0xa1 {
				return
			}
		case <-timeout:
			t.Fatal("the watcher didn't see the screen's latest change")
		}
	}
}

func start(t *testing.T, control *testcontrol.Server, hostname string, told func(string, any), shown func(string, []byte)) (*Screen, *network.Node) {
	node := networktest.Join(t, control, hostname)
	s, err := New(node, told, shown)
	if err != nil {
		t.Fatal(err)
	}
	routes := http.NewServeMux()
	node.Routes(routes)
	s.Routes(routes)
	if err := node.Serve(routes); err != nil {
		t.Fatal(err)
	}
	return s, node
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

// One encoder feeds every watcher, so it aims at the slowest connection and
// the largest picture, and small swings of the estimate aren't told.
func TestWanted(t *testing.T) {
	s := &Screen{watchers: map[*webrtc.PeerConnection]watcher{
		{}: {device: "phone", size: 1280, bitrate: 3_000_000},
		{}: {device: "mac", size: 2560, bitrate: 9_000_000},
		{}: {device: "ipad", bitrate: 6_000_000},
	}}
	if got := s.wanted(); got != (encoding{On: true, Bitrate: 3_000_000, Size: 2560}) {
		t.Fatalf("wanted %+v", got)
	}
	if !near(3_000_000, 3_200_000) || near(3_000_000, 3_400_000) {
		t.Fatal("near doesn't hold a 10 % step")
	}
}

// A frame is drawn only on an unbroken run from a whole key frame: not
// after a frame lost without a trace, nor from a key frame missing its start.
func TestChain(t *testing.T) {
	key := "\x00\x00\x00\x01\x67\x42\x00\x00\x00\x01\x68\xce\x00\x00\x00\x01\x65\x88" // SPS, PPS, key frame
	keyWithoutStart := "\x00\x00\x00\x01\x65\x88"
	delta := "\x00\x00\x00\x01\x41\x9a"
	var c chain
	for _, step := range []struct {
		frame       string
		first, last uint16
		drawn       bool
	}{
		{delta, 10, 10, false},
		{key, 11, 13, true},
		{delta, 14, 14, true},
		{delta, 16, 16, false}, // 15, a whole frame, never came
		{keyWithoutStart, 18, 19, false},
		{key, 20, 22, true},
		{delta, 23, 23, true},
	} {
		frame := &media.Sample{Data: []byte(step.frame), RTPHeaders: []*rtp.Header{{SequenceNumber: step.first}, {SequenceNumber: step.last}}}
		if c.drawable(frame) != step.drawn {
			t.Fatalf("packets %d to %d drawn: %v", step.first, step.last, !step.drawn)
		}
	}
}
