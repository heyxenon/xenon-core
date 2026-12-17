package talkto

import (
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/sound"
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/voice"
)

// Caller is the end that has the mic: it sends the sound to the device that
// listens, and hands this device's app what comes back.
type Caller struct {
	Link   Link
	Config voice.TalkToConfig
	Event  func(topic, body string)     // tells the app, as Host.Event does
	Speech func(pcm []byte)             // plays the natural voice, as Host.Speech does
	Played func() int64                 // what the app played, as Host.Played does
	Failed func(chat string, why error) // the talk ended by itself
	Label  func(device string) string   // how the person knows device

	mu      sync.Mutex
	device  string // "" while off
	chat    string
	hushes  int // hushes told to the app
	silence *time.Timer
	done    chan struct{} // closed when the talk ends
}

// Join starts listening for the device's answers.
func (c *Caller) Join() {
	c.Link.Handle(kindEvent, c.heardEvent)
	c.Link.Handle(kindSpeech, c.heardSpeech)
	c.Link.Handle(kindBeat, func(from string, _ json.RawMessage) { c.heard(from) })
	c.Link.OnLink(nil, c.lost)
}

// On says whether a talk is open.
func (c *Caller) On() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.device != ""
}

// Open starts a talk in o.Chat with device, which must be linked.
func (c *Caller) Open(device string, o Open) error {
	if !slices.Contains(c.Link.Linked(), device) {
		return &words.Word{Key: "voice.peer_unreachable", Args: words.Args{"device": c.Label(device)}}
	}
	c.Close()
	c.mu.Lock()
	c.device, c.chat, c.hushes, c.done = device, o.Chat, 0, make(chan struct{})
	c.silence = time.AfterFunc(seconds(c.Config.SilentSeconds), func() { c.fail("voice.peer_silent") })
	go c.reportPlayed(device, c.done)
	c.mu.Unlock()
	err := c.Link.Send(device, kindOpen, o)
	if err != nil {
		c.hangUp()
	}
	return err
}

// Send sends the mic's sound to the device, in frames.
func (c *Caller) Send(pcm []float32) {
	c.mu.Lock()
	device := c.device
	c.mu.Unlock()
	frame := int(c.Config.FrameSeconds * voice.Rate)
	for len(pcm) > 0 && device != "" {
		n := min(frame, len(pcm))
		_ = c.Link.Send(device, kindAudio, sound.Bytes(pcm[:n]))
		pcm = pcm[n:]
	}
}

// Hush tells the device the person stopped xenon.
func (c *Caller) Hush() {
	c.mu.Lock()
	device := c.device
	c.mu.Unlock()
	if device != "" {
		_ = c.Link.Send(device, kindHush, struct{}{})
	}
}

// Close ends the talk, if one is open, as the app's own talk ending does:
// what is said stops, and the app is told.
func (c *Caller) Close() {
	chat := c.hangUp()
	if chat == "" {
		return
	}
	c.Event("hush", "{}")
	body, _ := json.Marshal(map[string]any{"chat": chat, "on": false})
	c.Event("talk", string(body))
}

// hangUp ends the talk, tells the device, and says which chat it was in.
func (c *Caller) hangUp() (chat string) {
	c.mu.Lock()
	device, chat := c.device, c.chat
	if device == "" {
		c.mu.Unlock()
		return ""
	}
	c.device = ""
	c.silence.Stop()
	close(c.done)
	c.mu.Unlock()
	_ = c.Link.Send(device, kindClose, struct{}{})
	return chat
}

// fail ends the talk because the device is gone, and says why.
func (c *Caller) fail(key string) {
	c.mu.Lock()
	device, chat := c.device, c.chat
	c.mu.Unlock()
	if c.hangUp() != "" {
		c.Failed(chat, &words.Word{Key: key, Args: words.Args{"device": c.Label(device)}})
	}
}

// lost ends the talk if its device's link closed.
func (c *Caller) lost(device string) {
	c.mu.Lock()
	mine := c.device == device
	c.mu.Unlock()
	if mine {
		c.fail("voice.peer_lost")
	}
}

// heard notes a sign of life from device. It says whether device is the
// one talked to.
func (c *Caller) heard(device string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.device == "" || c.device != device {
		return false
	}
	c.silence.Reset(seconds(c.Config.SilentSeconds))
	return true
}

func (c *Caller) heardEvent(from string, body json.RawMessage) {
	var e event
	if json.Unmarshal(body, &e) != nil || !c.heard(from) {
		return
	}
	if e.Topic == "hush" {
		c.mu.Lock()
		c.hushes++ // before the app is told, which resets what it played
		c.mu.Unlock()
	}
	var talk struct{ On bool }
	if e.Topic == "talk" && json.Unmarshal(e.Body, &talk) == nil && !talk.On {
		c.hangUp() // the device ended it, and waits for this one to say it heard
	}
	c.Event(e.Topic, string(e.Body))
}

func (c *Caller) heardSpeech(from string, body json.RawMessage) {
	var pcm []byte
	if json.Unmarshal(body, &pcm) == nil && c.heard(from) {
		c.Speech(pcm)
	}
}

// reportPlayed tells device how much of its voice was played, which it
// needs to know when the person has heard it all, and what they missed.
func (c *Caller) reportPlayed(device string, done <-chan struct{}) {
	tick := time.NewTicker(seconds(c.Config.PlayedSeconds))
	defer tick.Stop()
	var last played
	for {
		select {
		case <-done:
			return
		case <-tick.C:
		}
		c.mu.Lock()
		hushes := c.hushes // before Played, so a hush between them makes the report old, not new
		c.mu.Unlock()
		now := played{Heard: c.Played(), Hushes: hushes}
		if now != last {
			last = now
			_ = c.Link.Send(device, kindPlayed, now)
		}
	}
}

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }
