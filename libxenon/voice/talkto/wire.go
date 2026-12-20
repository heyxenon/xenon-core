// Package talkto is talking to another device: this device's mic goes to it
// over the peer link, and what it hears, thinks and says comes back, to be
// played here (../README.md#talking-to-another-device).
package talkto

import "encoding/json"

// Link is the peer link the talk rides on; network.Node is one.
type Link interface {
	Send(device, kind string, v any) error
	Handle(kind string, handle func(from string, body json.RawMessage))
	OnLink(opened, closed func(device string))
	Linked() []string
}

// What each end tells the other. The sound is raw float32 samples as bytes,
// which JSON carries as base64.
// ponytail: about 85 KB/s up and 128 KB/s back is fine on a tailnet; 16-bit
// halves it, and Opus is the step after if a slow link needs it.
const (
	kindOpen   = "voice_open"   // caller: start, an Open
	kindAudio  = "voice_audio"  // caller: the mic's sound, 16 kHz
	kindHush   = "voice_hush"   // caller: the person stopped xenon
	kindClose  = "voice_close"  // caller: end
	kindPlayed = "voice_played" // caller: how much of the voice was played
	kindEvent  = "voice_event"  // listener: an event for the app
	kindSpeech = "voice_speech" // listener: the natural voice's sound, 24 kHz
	kindBeat   = "voice_beat"   // listener: still here
)

// Open starts a talk on the device that listens.
type Open struct {
	Chat        string
	Wake        bool            // "Hey xenon" began it, and is the start of the sound
	Anyone      bool            // the owner check is off
	CancelsEcho bool            // the mic cancels the echo of xenon's voice
	Owner       json.RawMessage // the caller's owner voice, as its mic hears it
}

type event struct {
	Topic string
	Body  json.RawMessage
}

type played struct {
	Heard  int64
	Hushes int // the hushes the caller had seen, so a report from before one is dropped
}
