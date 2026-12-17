package talkto

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/sound"
	"github.com/heyxenon/xenon-core/libxenon/voice"
)

// Host is the voice pipeline of the device that listens: it hears a guest's
// sound as if from its own mic, and answers the guest, not its own app.
type Host interface {
	// Admit starts hearing g, or refuses, telling g why.
	Admit(g *Guest) error
	Hear(pcm []float32)
	Hush()
	// End ends the talk with the guest.
	End()
}

// Listener is the end that hears: it takes a caller's sound into its own
// voice pipeline, and sends back the events and sound that come out.
type Listener struct {
	Link   Link
	Host   Host
	Config voice.TalkToConfig

	mu    sync.Mutex
	guest *Guest
	done  chan struct{} // closed when the guest's talk ends
}

// Guest is a caller being listened to. Its methods are where the pipeline's
// events, sound and played count go to and come from.
type Guest struct {
	Open
	Device string

	link   Link
	mu     sync.Mutex
	hushes int   // hushes told
	heard  int64 // what the caller played since the last one
}

// Join starts listening for callers.
func (l *Listener) Join() {
	l.Link.Handle(kindOpen, l.opened)
	l.Link.Handle(kindAudio, l.audio)
	l.Link.Handle(kindHush, func(from string, _ json.RawMessage) {
		if l.from(from) {
			l.Host.Hush()
		}
	})
	l.Link.Handle(kindClose, func(from string, _ json.RawMessage) {
		if l.from(from) {
			l.end()
		}
	})
	l.Link.Handle(kindPlayed, l.played)
	gone := func(device string) {
		if l.from(device) {
			l.end()
		}
	}
	l.Link.OnLink(gone, gone) // a link that opens anew replaces the old without closing it: the caller started over
}

// Tell sends the caller's app an event.
func (g *Guest) Tell(topic string, v any) {
	body, _ := json.Marshal(v)
	if topic == "hush" {
		g.mu.Lock()
		g.hushes, g.heard = g.hushes+1, 0
		g.mu.Unlock()
	}
	_ = g.link.Send(g.Device, kindEvent, event{topic, body})
}

// Speech sends the caller the natural voice's sound to play.
func (g *Guest) Speech(pcm []byte) { _ = g.link.Send(g.Device, kindSpeech, pcm) }

// Played is how much of what xenon said since the last hush the caller has
// played, as it last told.
func (g *Guest) Played() int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.heard
}

func (l *Listener) from(device string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.guest != nil && l.guest.Device == device
}

func (l *Listener) opened(from string, body json.RawMessage) {
	g := &Guest{Device: from, link: l.Link}
	if json.Unmarshal(body, &g.Open) != nil {
		return
	}
	if l.from(from) {
		l.end() // the caller starts anew
	}
	if l.Host.Admit(g) != nil {
		return
	}
	l.mu.Lock()
	l.guest, l.done = g, make(chan struct{})
	go l.beat(g, l.done)
	l.mu.Unlock()
}

func (l *Listener) audio(from string, body json.RawMessage) {
	var pcm []byte
	if json.Unmarshal(body, &pcm) == nil && l.from(from) {
		l.Host.Hear(sound.Floats(pcm))
	}
}

func (l *Listener) played(from string, body json.RawMessage) {
	var p played
	l.mu.Lock()
	g := l.guest
	l.mu.Unlock()
	if g == nil || g.Device != from || json.Unmarshal(body, &p) != nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if p.Hushes == g.hushes { // a report from before the last hush is old
		g.heard = p.Heard
	}
}

// end ends the talk with the guest.
func (l *Listener) end() {
	l.mu.Lock()
	g, done := l.guest, l.done
	l.guest = nil
	l.mu.Unlock()
	if g != nil {
		close(done)
		l.Host.End()
	}
}

// beat tells the caller this device is still here, so it can tell a quiet
// listener from a lost one.
func (l *Listener) beat(g *Guest, done <-chan struct{}) {
	tick := time.NewTicker(seconds(l.Config.BeatSeconds))
	defer tick.Stop()
	for {
		select {
		case <-done:
			return
		case <-tick.C:
			_ = l.Link.Send(g.Device, kindBeat, struct{}{})
		}
	}
}
