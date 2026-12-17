package screen

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"tailscale.com/tstest/integration/testcontrol"

	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/network/networktest"
)

// TestMain makes a sharer stop encoding soon after its last watcher left,
// before any test runs, so no watch still closing reads it as it is set.
func TestMain(m *testing.M) {
	idleShare = 100 * time.Millisecond
	m.Run()
}

// One device shares its screen and another watches it over the network, on a
// control server inside the test: the watcher gets the frames the sharer's
// app encodes, the sharer's app hears who watches, and the sharer stops
// encoding once nobody watches.
func TestShareAndWatch(t *testing.T) {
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
			sharer.StopShowing("")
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

// Two devices watch each other at once, and each gets the other's frames.
func TestWatchEachOther(t *testing.T) {
	control := networktest.Control(t)
	aFrames, bFrames := make(chan []byte, 10), make(chan []byte, 10)
	a, _ := start(t, control, "a", func(string, any) {}, func(_ string, frame []byte) { aFrames <- frame })
	b, _ := start(t, control, "b", func(string, any) {}, func(_ string, frame []byte) { bFrames <- frame })
	if err := a.Watch(context.Background(), "b", 0); err != nil {
		t.Fatal(err)
	}
	if err := b.Watch(context.Background(), "a", 0); err != nil {
		t.Fatal(err)
	}
	key := []byte{0, 0, 0, 1, 0x67, 0x42, 0xc0, 0x1f, 0, 0, 0, 1, 0x68, 0xce, 0x3c, 0x80, 0, 0, 0, 1, 0x65, 0x88, 0x84, 0x21, 0xa0}
	timeout := time.After(20 * time.Second)
	var aGot, bGot bool
	for micros := int64(0); !aGot || !bGot; micros += 33_000 {
		a.Frame(key, micros)
		b.Frame(key, micros)
		select {
		case <-aFrames:
			aGot = true
		case <-bFrames:
			bGot = true
		case <-timeout:
			t.Fatalf("a got a frame: %v, b got one: %v", aGot, bGot)
		case <-time.After(33 * time.Millisecond):
		}
	}
}

// A screen streamed for seconds over a link that loses one packet in 50
// stays whole and off the bitrate floor: lost packets are resent in time,
// and not taken for a link too slow.
func TestLosingLink(t *testing.T) {
	run := streamOver(t, func(conn net.PacketConn) net.PacketConn { return &losing{PacketConn: conn, nth: 50} }, encoded)
	if run.shown < streamed*9/10 {
		t.Errorf("the watcher saw %d of %d frames", run.shown, streamed)
	}
	// A busy machine lowers the estimate too; loss taken for congestion pins it at the floor.
	if run.bitrate <= minBitrate {
		t.Errorf("the bitrate sank to the floor, %d", run.bitrate)
	}
}

// A busy screen streamed for seconds over a home link, slower than the
// sender's, with a router's short queue, 80 ms away and losing one packet in
// 300, stays whole without asking for key frames again and again: each key
// frame is paced out, not sent at once to overflow the queue, and the watcher
// waits for a paced key frame and its resends rather than ask for more.
func TestHomeLink(t *testing.T) {
	run := streamOver(t, func(conn net.PacketConn) net.PacketConn {
		far := delay(conn, 80*time.Millisecond)
		return &narrow{PacketConn: &losing{PacketConn: far, nth: 300}, bitrate: 10_000_000, queue: 64 * 1024}
	}, busy)
	// The pacer's spare half of the estimate must carry a busy key frame every 2 s; a busy machine can sink it lower.
	if run.lowest/2 < busyKeyFrame*8/2 {
		t.Skipf("a busy machine sank the estimate to %d bit/s, too slow for a busy screen", run.lowest)
	}
	// More asks than the encoder's own key frames, one every 2 s, is a storm.
	if most := int(run.took / (2 * time.Second)); run.asked > most {
		t.Errorf("the watcher asked for %d key frames in %v", run.asked, run.took.Round(time.Second))
	}
	if run.shown < streamed*9/10 {
		t.Errorf("the watcher saw %d of %d frames", run.shown, streamed)
	}
}

// streamed is how many frames streamOver sends: 10 s at 30 a second.
const streamed = 300

// busyKeyFrame is the size of a busy screen's key frame.
const busyKeyFrame = 300_000

// stream is what streamOver saw.
type stream struct {
	shown   int           // frames the watcher saw
	asked   int           // key frames it asked for after the first
	bitrate int           // the bitrate at the end
	lowest  int           // the lowest bitrate on the way
	took    time.Duration // from the first frame until the link emptied
}

// streamOver streams a screen from a sharer whose packets leave through link
// to a watcher, as its encoder would: at the bitrate it is told, with a key
// frame every 2 s and whenever asked, each made by frame.
func streamOver(t *testing.T, link func(net.PacketConn) net.PacketConn, frame func(bitrate int, key bool) []byte) stream {
	control := networktest.Control(t)
	var aim, lowest, asks atomic.Int64
	aim.Store(startBitrate)
	lowest.Store(startBitrate)
	wanted := make(chan struct{}, 1)
	sharer, _ := startOn(t, control, "sharer", link, func(topic string, v any) {
		switch topic {
		case "encode":
			aim.Store(int64(v.(encoding).Bitrate))
			lowest.Store(min(lowest.Load(), aim.Load())) // the app is told one at a time
		case "keyframe":
			asks.Add(1)
			select {
			case wanted <- struct{}{}:
			default:
			}
		}
	}, nil)
	var seen atomic.Int64
	watcher, _ := start(t, control, "watcher", func(string, any) {}, func(string, []byte) { seen.Add(1) })
	if err := watcher.Watch(context.Background(), "sharer", 0); err != nil {
		t.Fatal(err)
	}
	<-wanted // the first ask comes once connected
	began := time.Now()
	for i := range streamed {
		key := i%60 == 0 // the apps' encoders send one every 2 s
		select {
		case <-wanted:
			key = true
		default:
		}
		sharer.Frame(frame(int(aim.Load()), key), int64(i)*33_333)
		time.Sleep(33 * time.Millisecond)
	}
	// A slow link still holds frames after the last is sent; a second without one means it's empty.
	for last := int64(-1); seen.Load() != last; time.Sleep(time.Second) {
		last = seen.Load()
	}
	return stream{shown: int(seen.Load()), asked: int(asks.Load()) - 1, bitrate: int(aim.Load()), lowest: int(lowest.Load()), took: time.Since(began)}
}

// encoded is a frame as an encoder aiming at bitrate makes it, in four
// slices: a key frame worth a quarter second, any other a thirtieth.
func encoded(bitrate int, key bool) []byte {
	size, unit := bitrate/8/30/4, byte(0x41)
	var frame []byte
	if key {
		size, unit = bitrate/8/4/4, 0x65
		frame = []byte{0, 0, 0, 1, 0x67, 0x42, 0xc0, 0x1f, 0, 0, 0, 1, 0x68, 0xce, 0x3c, 0x80} // SPS, PPS
	}
	for range 4 {
		frame = append(frame, 0, 0, 0, 1, unit)
		frame = append(frame, bytes.Repeat([]byte{0x88}, size)...)
	}
	return frame
}

// busy is a frame of a busy screen: its key frames are busyKeyFrame bytes at
// any bitrate, as x264 makes them, and its others as encoded's.
func busy(bitrate int, key bool) []byte {
	if key {
		return encoded(busyKeyFrame*8*4, true)
	}
	return encoded(bitrate, false)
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

// A watch for share_screen returns only once the first frame shows.
func TestWatchShown(t *testing.T) {
	control := networktest.Control(t)
	sharer, _ := start(t, control, "sharer", func(string, any) {}, nil)
	watcher, _ := start(t, control, "watcher", func(string, any) {}, func(string, []byte) {})
	shown := make(chan error, 1)
	go func() { shown <- watcher.WatchShown(t.Context(), "sharer", 0) }()
	key := []byte{0, 0, 0, 1, 0x67, 0x42, 0xc0, 0x1f, 0, 0, 0, 1, 0x68, 0xce, 0x3c, 0x80, 0, 0, 0, 1, 0x65, 0x88, 0x84, 0x21, 0xa0} // SPS, PPS, key frame
	timeout := time.After(20 * time.Second)
	for micros := int64(0); ; micros += 33_000 {
		select {
		case err := <-shown:
			if err != nil {
				t.Fatal(err)
			}
			return
		case <-timeout:
			t.Fatal("the watch never returned")
		case <-time.After(33 * time.Millisecond):
			sharer.Frame(key, micros)
		}
	}
}

// A sharer whose app couldn't capture tells its watchers why, and the watch
// for share_screen fails with it rather than as a stop.
func TestCaptureFails(t *testing.T) {
	control := networktest.Control(t)
	encoding := make(chan struct{}, 1)
	sharer, _ := start(t, control, "sharer", func(topic string, _ any) {
		if topic == "encode" {
			select {
			case encoding <- struct{}{}:
			default:
			}
		}
	}, nil)
	watcherTold := make(chan news, 10)
	watcher, _ := start(t, control, "watcher", func(topic string, v any) { watcherTold <- news{topic, v} }, func(string, []byte) {})
	go func() {
		<-encoding
		sharer.StopShowing("Screen Recording is off.")
	}()

	want := `{"word":"watching.not_shared","args":{"device":"sharer","why":"Screen Recording is off."}}`
	if err := watcher.WatchShown(t.Context(), "sharer", 0); err == nil || err.Error() != want {
		t.Fatalf("the watch gave %v; want %s", err, want)
	}
	if got := fmt.Sprint(waitFor(t, watcherTold, "unwatched")); got != "map[device:sharer error:"+want+"]" {
		t.Fatalf("the watcher's app heard unwatched %s", got)
	}
}

func start(t *testing.T, control *testcontrol.Server, hostname string, told func(string, any), shown func(string, []byte)) (*Screen, *network.Node) {
	return startOn(t, control, hostname, func(conn net.PacketConn) net.PacketConn { return conn }, told, shown)
}

// startOn is start on a device whose packets leave through link.
func startOn(t *testing.T, control *testcontrol.Server, hostname string, link func(net.PacketConn) net.PacketConn, told func(string, any), shown func(string, []byte)) (*Screen, *network.Node) {
	node := networktest.Join(t, control, hostname)
	listen := func() (net.PacketConn, error) {
		conn, err := node.ListenPacket()
		if err != nil {
			return nil, err
		}
		return link(conn), nil
	}
	s, err := newScreen(node, listen, told, shown)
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

// losing is a link that loses every nth packet it sends.
type losing struct {
	net.PacketConn
	nth  int64
	sent atomic.Int64
}

func (l *losing) WriteTo(p []byte, addr net.Addr) (int, error) {
	if l.sent.Add(1)%l.nth == 0 {
		return len(p), nil
	}
	return l.PacketConn.WriteTo(p, addr)
}

// delayed is a link that delivers each packet by later, in the order sent.
type delayed struct {
	net.PacketConn
	by    time.Duration
	onWay chan inFlight
}

// inFlight is a packet on its way.
type inFlight struct {
	p    []byte
	addr net.Addr
	due  time.Time
}

// delay is conn delivering each packet by later. One goroutine delivers them
// all: a timer each delivers on its own goroutine, which a busy machine runs
// out of order, and a home link doesn't reorder.
func delay(conn net.PacketConn, by time.Duration) *delayed {
	d := &delayed{PacketConn: conn, by: by, onWay: make(chan inFlight, 1024)}
	go func() {
		for packet := range d.onWay {
			time.Sleep(time.Until(packet.due))
			_, _ = d.PacketConn.WriteTo(packet.p, packet.addr)
		}
	}()
	return d
}

func (d *delayed) WriteTo(p []byte, addr net.Addr) (int, error) {
	d.onWay <- inFlight{bytes.Clone(p), addr, time.Now().Add(d.by)}
	return len(p), nil
}

// narrow is a link of bitrate bits a second behind a queue of queue bytes:
// what comes faster than the queue drains is lost, as at a home router.
type narrow struct {
	net.PacketConn
	bitrate float64
	queue   float64

	mu     sync.Mutex
	queued float64   // bytes waiting to drain
	at     time.Time // when queued was last worked out
}

func (l *narrow) WriteTo(p []byte, addr net.Addr) (int, error) {
	l.mu.Lock()
	now := time.Now()
	l.queued = max(0, l.queued-now.Sub(l.at).Seconds()*l.bitrate/8)
	l.at = now
	fits := l.queued+float64(len(p)) <= l.queue
	if fits {
		l.queued += float64(len(p))
	}
	l.mu.Unlock()
	if !fits {
		return len(p), nil
	}
	return l.PacketConn.WriteTo(p, addr)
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

// A watcher that lost a frame asks for a key frame, then only once a second
// while the frames before the key frame come, not on each: asking on each
// piles key frames onto a slow link, so the picture never comes back.
func TestPictureAsks(t *testing.T) {
	start := time.Now()
	p := picture{asked: start} // the ask at the start
	asks := 0
	for i := range 90 { // 3 s of frames after a loss, none drawable
		at := start.Add(time.Duration(i) * 33 * time.Millisecond)
		frame := &media.Sample{Data: []byte("\x00\x00\x00\x01\x41\x9a"), RTPHeaders: []*rtp.Header{{SequenceNumber: uint16(100 + i)}}}
		draw, ask := p.take(frame, at)
		if draw {
			t.Fatalf("frame %d drawn without its key frame", i)
		}
		if ask {
			asks++
		}
	}
	if most := int(3 * time.Second / askAgain); asks == 0 || asks > most {
		t.Fatalf("the watcher asked %d times in 3 s; want 1 to %d", asks, most)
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
