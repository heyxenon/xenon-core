package talkto

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/nettest"
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/voice"
)

var config = voice.TalkToConfig{FrameSeconds: 0.04, BeatSeconds: 0.01, SilentSeconds: 0.3, PlayedSeconds: 0.01}

// recorder is a listening device's pipeline that writes down what it is given.
type recorder struct {
	mu     sync.Mutex
	heard  [][]float32
	hushed int
	ended  chan struct{}
	guest  *Guest
}

func (r *recorder) Admit(g *Guest) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.guest = g
	return nil
}
func (r *recorder) Hear(pcm []float32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.heard = append(r.heard, pcm)
}
func (r *recorder) Hush() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hushed++
}
func (r *recorder) End() { close(r.ended) }

type pair struct {
	phone  *Caller
	mac    *recorder
	link   *nettest.Loop
	events chan string
	failed chan error
}

func newPair(t *testing.T, listens bool) *pair {
	phoneEnd, macEnd := nettest.NewLoop(t, "phone", "mac")
	p := &pair{mac: &recorder{ended: make(chan struct{})}, link: phoneEnd, events: make(chan string, 100), failed: make(chan error, 1)}
	p.phone = &Caller{Link: phoneEnd, Config: config, Label: func(d string) string { return d }, Played: func() int64 { return 0 }, Speech: func([]byte) {},
		Event:  func(topic, body string) { p.events <- topic },
		Failed: func(_ string, why error) { p.failed <- why }}
	p.phone.Join()
	if listens {
		(&Listener{Link: macEnd, Host: p.mac, Config: config}).Join()
	}
	return p
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never happened: " + what)
		}
	}
}

func key(err error) string {
	if w := words.Of(err.Error()); w != nil {
		return w.Key
	}
	return err.Error()
}

// The mic's sound reaches the other device whole, in order, in frames no
// longer than FrameSeconds; a hush and the end reach it too.
func TestSoundHushAndEndCross(t *testing.T) {
	p := newPair(t, true)
	if err := p.phone.Open("mac", Open{Chat: "c1"}); err != nil {
		t.Fatal(err)
	}
	sent := make([]float32, 3500)
	for i := range sent {
		sent[i] = float32(i)
	}
	p.phone.Send(sent)
	p.phone.Hush()
	waitFor(t, "the hush", func() bool { p.mac.mu.Lock(); defer p.mac.mu.Unlock(); return p.mac.hushed == 1 })
	var got []float32
	for _, f := range p.mac.heard {
		if len(f) > int(config.FrameSeconds*voice.Rate) {
			t.Fatalf("a frame of %d samples is longer than %v s", len(f), config.FrameSeconds)
		}
		got = append(got, f...)
	}
	if len(got) != len(sent) || got[0] != 0 || got[len(got)-1] != sent[len(sent)-1] {
		t.Fatalf("the other device heard %d samples, want the %d sent, in order", len(got), len(sent))
	}
	p.phone.Close()
	<-p.mac.ended
}

// A report of what was played from before a hush is old, and is dropped.
func TestPlayedFromBeforeAHushIsDropped(t *testing.T) {
	p := newPair(t, true)
	_ = p.phone.Open("mac", Open{Chat: "c1"})
	waitFor(t, "the guest", func() bool { p.mac.mu.Lock(); defer p.mac.mu.Unlock(); return p.mac.guest != nil })
	g := p.mac.guest
	g.Tell("hush", struct{}{})
	l := Listener{}
	l.guest = g
	body, _ := json.Marshal(played{Heard: 9, Hushes: 0})
	l.played("phone", body)
	if g.Played() != 0 {
		t.Fatalf("played is %d after a report from before the hush", g.Played())
	}
	body, _ = json.Marshal(played{Heard: 4, Hushes: 1})
	l.played("phone", body)
	if g.Played() != 4 {
		t.Fatalf("played is %d, want the 4 reported after the hush", g.Played())
	}
}

// A device that can't be reached, that goes quiet, or whose link is lost
// ends the talk with a word.
func TestPeerLossSaysSo(t *testing.T) {
	p := newPair(t, true)
	p.link.Cut()
	if err := p.phone.Open("mac", Open{}); err == nil || key(err) != "voice.peer_unreachable" {
		t.Fatalf("opening a talk with a device not linked gave %v", err)
	}

	p = newPair(t, true)
	_ = p.phone.Open("mac", Open{Chat: "c1"})
	waitFor(t, "the guest", func() bool { p.mac.mu.Lock(); defer p.mac.mu.Unlock(); return p.mac.guest != nil })
	p.link.Cut()
	if key(<-p.failed) != "voice.peer_lost" || !isClosed(p.mac.ended) {
		t.Fatal("a lost link didn't end the talk on both devices with peer_lost")
	}

	p = newPair(t, false) // nobody listens, so nothing answers
	_ = p.phone.Open("mac", Open{Chat: "c1"})
	select {
	case why := <-p.failed:
		if key(why) != "voice.peer_silent" {
			t.Fatalf("a silent device gave %v", why)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a silent device never ended the talk")
	}
}

func isClosed(c chan struct{}) bool {
	select {
	case <-c:
		return true
	case <-time.After(time.Second):
		return false
	}
}
