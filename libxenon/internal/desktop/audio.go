package desktop

import (
	"encoding/json"
	"log"
	"slices"
	"sync"

	"github.com/gen2brain/malgo"

	"github.com/heyxenon/xenon-core/libxenon/internal/sound"
	"github.com/heyxenon/xenon-core/libxenon/voice"
)

// The desktop apps have no sound code: their Go side opens the default mic
// and speaker itself, with miniaudio (WASAPI on Windows, PulseAudio or ALSA
// on Linux), and speaks in the computer's own voice (speak.go).

// speaker plays xenon's natural voice. There is one speaker, as there is
// one app in the process.
var speaker player

// player plays the sound queued for it, and counts what the person heard
// since the last hush.
type player struct {
	mu     sync.Mutex
	queue  []float32
	played int64         // samples played
	device *malgo.Device // opened on the first sound
}

// Speech queues xenon's next sound for the default speaker: 24 kHz mono
// float32 little-endian. Without a speaker, it counts as heard, so talk
// doesn't wait for it.
func (Host) Speech(pcm []byte) {
	speaker.mu.Lock()
	defer speaker.mu.Unlock()
	if speaker.device == nil && speaker.open() != nil {
		speaker.played += int64(len(pcm) / 4)
		return
	}
	speaker.queue = append(speaker.queue, sound.Floats(pcm)...)
}

// Played is what the person heard since the last hush: samples played, and
// characters of the device voice.
func (Host) Played() int64 {
	speaker.mu.Lock()
	defer speaker.mu.Unlock()
	return speaker.played + deviceVoice.heard()
}

// Told takes the events about xenon's voice: "hush" stops both voices and
// counts from nothing again; "speak" is said in the computer's own voice.
func (Host) Told(topic, body string) {
	switch topic {
	case "hush":
		deviceVoice.hush()
		speaker.mu.Lock()
		speaker.queue, speaker.played = nil, 0
		speaker.mu.Unlock()
	case "speak":
		var said struct{ Text string }
		_ = json.Unmarshal([]byte(body), &said)
		deviceVoice.say(said.Text)
	}
}

// open opens the default speaker, which then plays until the app ends:
// quiet when nothing is queued. p.mu is held.
func (p *player) open() error {
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return err
	}
	config := malgo.DefaultDeviceConfig(malgo.Playback)
	config.Playback.Format, config.Playback.Channels, config.SampleRate = malgo.FormatF32, 1, voice.SpeechRate
	device, err := malgo.InitDevice(ctx.Context, config, malgo.DeviceCallbacks{Data: func(out, _ []byte, _ uint32) { p.pull(out) }})
	if err == nil {
		err = device.Start()
	}
	if err != nil {
		_ = ctx.Uninit()
		ctx.Free()
		return err
	}
	p.device = device
	return nil
}

// pull fills out with the next queued sound, and quiet once there is none.
func (p *player) pull(out []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := min(len(p.queue), len(out)/4)
	copy(out, sound.Bytes(p.queue[:n]))
	clear(out[4*n:])
	p.queue, p.played = p.queue[n:], p.played+int64(n)
}

// Listen opens the default mic and hands hear its sound as it comes: 16 kHz
// mono float32 little-endian, 100 ms at a time. It hears through the
// system's echo cancelling where there is one for xenon (listen_*.go), and
// says so; stop closes it.
func (Host) Listen(hear func(pcm []byte)) (stop func(), cancelsEcho bool, err error) {
	if stop, err = listenEchoFree(hear); err == nil {
		return stop, true, nil
	}
	log.Printf("voice: %v, so xenon stops hearing while its device voice speaks", err)
	stop, err = listen(hear)
	return stop, false, err
}

// listen opens the default mic as it is.
func listen(hear func(pcm []byte)) (stop func(), err error) {
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return nil, err
	}
	config := malgo.DefaultDeviceConfig(malgo.Capture)
	config.Capture.Format, config.Capture.Channels, config.SampleRate = malgo.FormatF32, 1, voice.Rate
	config.PeriodSizeInMilliseconds = 100
	device, err := malgo.InitDevice(ctx.Context, config, malgo.DeviceCallbacks{Data: func(_, in []byte, _ uint32) { hear(slices.Clone(in)) }})
	if err == nil {
		err = device.Start()
	}
	if err != nil {
		_ = ctx.Uninit()
		ctx.Free()
		return nil, err
	}
	return func() {
		device.Uninit()
		_ = ctx.Uninit()
		ctx.Free()
	}, nil
}
