package bind

import (
	"encoding/json"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/heyxenon/xenon/libxenon/internal/sound"
	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/thinking/local"
	"github.com/heyxenon/xenon/libxenon/voice"
)

// hearing is the Go end of the mic: the app hands it the sound, and it
// hears "Hey xenon" while wake is on, and the person's turns while talk is
// on.
type hearing struct {
	x      *Xenon
	frames chan []float32
	busy   atomic.Bool // hearing sound now
	talk   *voice.Talk

	pending []float32 // sound that came while hearing got ready

	mu          sync.Mutex
	ears        *voice.Ears // nil until open
	opening     bool
	failed      bool   // hearing didn't open: not tried again until a call asks for it
	fresh       bool   // talk turned, or a recording plays: the line being heard is forgotten
	wakeAgain   bool   // the app said what to hear, as after its mic opened again, or a recording plays: the wake word starts over
	wake        bool   // the wake word is on
	chat        string // the chat on screen, which a wake talks in; "" starts one
	playing     bool   // hear_file plays a recording: the mic's sound is not heard
	cancelsEcho bool   // the app's mic cancels the echo of xenon's voice; Go's own, on desktops, doesn't
	micOff      func() // closes the mic Go opened itself, on desktops
}

func newHearing(x *Xenon) *hearing {
	h := &hearing{x: x, frames: make(chan []float32, x.voice.MicQueue)}
	h.talk = &voice.Talk{Ask: h.ask, Stop: h.stop, Tell: x.send, Speech: x.host.Speech, Played: x.host.Played, Behind: h.behind, Config: x.voice}
	go h.run()
	return h
}

// Hear takes the next sound from the mic: 16 kHz mono float32
// little-endian samples, best 100-200 ms at a time. The app calls it from
// one thread while the mic is open: while wake or talk is on. It returns at
// once.
func (x *Xenon) Hear(pcm []byte) {
	x.hearing.mu.Lock()
	playing := x.hearing.playing
	x.hearing.mu.Unlock()
	if !playing {
		x.hearing.push(sound.Floats(pcm))
	}
}

func (h *hearing) push(pcm []float32) {
	select {
	case h.frames <- pcm:
	default:
	}
}

// voiceCall is the voice call named name, or nil if there's none.
func voiceCall(name string, h *hearing) func(args string) (string, error) {
	switch name {
	case "hearing": // {"wake":true,"chat":"…","cancelsEcho":true}: the wake word, the chat on screen a wake talks in, and whether the app's mic cancels the echo of xenon's voice; told each time the mic opens
		return with(func(a struct {
			Wake, CancelsEcho bool
			Chat              string
		}) error {
			h.mu.Lock()
			h.wake, h.chat, h.cancelsEcho, h.wakeAgain = a.Wake, a.Chat, a.CancelsEcho, true
			h.mu.Unlock()
			h.ready()
			return nil
		})
	case "talk": // {"chat":"…","on":true}, the mic button; chat "" starts one, which the event "talk" names
		return with(func(a struct {
			Chat string
			On   bool
		}) error {
			h.talk.Set(a.Chat, a.On)
			h.mu.Lock()
			h.fresh = true
			h.mu.Unlock()
			h.ready()
			return nil
		})
	case "hear_file": // {"path":"…"}: a .wav or .f32 heard as if from the mic, at its pace
		return with(func(a struct{ Path string }) error { return h.playFile(a.Path) })
	}
	return nil
}

// ready gets hearing ready for what was asked of it, trying again if it
// failed before, and opens or closes the mic on desktops, where Go opens it.
func (h *hearing) ready() {
	h.mu.Lock()
	h.failed = false
	h.mu.Unlock()
	h.useMic()
}

// useMic opens the mic while wake or talk is on, or closes it, where the
// Host opens it for Go: the desktops, whose apps have no sound code.
func (h *hearing) useMic() {
	mic, ok := h.x.host.(interface {
		Listen(hear func(pcm []byte)) (stop func(), err error)
	})
	if !ok {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	switch wanted := h.wake || h.talk.On() != ""; {
	case wanted && h.micOff == nil:
		off, err := mic.Listen(h.x.Hear)
		if err != nil {
			h.x.send("hearing", failed(err))
			return
		}
		h.micOff = off
	case !wanted && h.micOff != nil:
		h.micOff()
		h.micOff = nil
	}
}

func (h *hearing) run() {
	for {
		select {
		case <-h.x.ctx.Done():
			h.mu.Lock()
			if h.ears != nil {
				h.ears.Close()
				h.ears = nil
			}
			h.mu.Unlock()
			return
		case pcm := <-h.frames:
			h.busy.Store(true)
			h.hear(pcm)
			h.busy.Store(false)
		}
	}
}

// behind says whether sound has come that hearing hasn't heard yet, so a
// pause in it isn't the person's turn ending.
func (h *hearing) behind() bool { return h.busy.Load() || len(h.frames) > 0 }

func (h *hearing) hear(pcm []float32) {
	h.mu.Lock()
	ears, fresh, wakeAgain, cancelsEcho, wake := h.ears, h.fresh, h.wakeAgain, h.cancelsEcho, h.wake
	h.fresh, h.wakeAgain = false, false
	h.mu.Unlock()
	listen := h.talk.Tick(cancelsEcho)
	defer h.useMic() // a wake's talk may have ended
	if !wake && !listen {
		h.pending = nil
		return
	}
	if ears == nil {
		whileReady := int(h.x.voice.WhileReadySeconds * voice.Rate)
		h.pending = append(h.pending, pcm...)[max(0, len(h.pending)+len(pcm)-whileReady):]
		h.open()
		return
	}
	if fresh {
		ears.Reset()
	}
	if wakeAgain {
		ears.ResetWake()
	}
	if h.pending != nil {
		pcm, h.pending = append(h.pending, pcm...), nil
	}
	heard, err := ears.Hear(pcm, listen, wake)
	if err != nil {
		h.x.send("hearing", failed(&words.Word{Key: "voice.stopped_hearing", Args: words.Args{"why": err.Error()}}))
		return
	}
	for _, hd := range heard {
		if hd.Woke {
			h.woke(ears, hd)
		} else {
			h.heard(hd)
		}
	}
}

// woke takes "Hey xenon": it starts talk in the chat on screen, or a new
// one, and hears what was said right after it. One said over xenon's own
// voice is that voice heard back.
func (h *hearing) woke(ears *voice.Ears, hd voice.Heard) {
	if h.talk.Overlaps(hd.Ago) {
		return
	}
	h.mu.Lock()
	chat := h.chat
	h.mu.Unlock()
	h.x.send("woke", map[string]string{"chat": h.talk.Woke(chat)})
	for _, after := range ears.AfterWake() {
		h.heard(after)
	}
}

// heard tells the app and talk the words heard.
func (h *hearing) heard(hd voice.Heard) {
	h.x.send("heard", map[string]any{"words": hd.Words, "done": hd.Done})
	h.talk.Heard(hd)
}

// open gets hearing ready in the background, downloading it the first
// time, then the natural voice. If hearing fails, it says so once, and
// tries again when a call asks for it.
func (h *hearing) open() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.opening || h.ears != nil || h.failed {
		return
	}
	h.opening = true
	go func() {
		ears, err := h.openEars()
		h.mu.Lock()
		defer h.mu.Unlock()
		h.opening, h.failed, h.ears = false, err != nil, ears
		if err != nil {
			h.x.send("hearing", failed(err))
			return
		}
		h.x.send("hearing", map[string]string{"state": "ready"})
		// The iPhone speaks in its own voice for now (owner, 2026-11-29).
		if runtime.GOOS != "ios" {
			go h.naturalVoice()
		}
	}()
}

func (h *hearing) openEars() (*voice.Ears, error) {
	lowEnd := h.x.voice.LowEnd()
	err := voice.Get(h.x.ctx, h.x.dir, h.x.voice.Hearing(lowEnd), func(percent int) {
		h.x.send("hearing", map[string]any{"state": "getting_ready", "percent": percent})
	})
	if err != nil {
		return nil, err
	}
	return voice.OpenEars(h.x.voice, h.x.dir, h.x.libs, lowEnd)
}

// naturalVoice downloads Pocket TTS, runs it on a llama-server of its own,
// and has talk speak with it; the device voice speaks until then, and again
// if it ends.
func (h *hearing) naturalVoice() {
	ctx, c := h.x.ctx, h.x.voice.NaturalVoice
	parts := c.Model.Parts()
	if err := voice.Get(ctx, h.x.dir, parts, func(int) {}); err != nil {
		return
	}
	files := local.Files{Model: parts[0].Path(h.x.dir), Picture: parts[1].Path(h.x.dir)}
	server, err := local.StartVoice(ctx, files, c.Voice, local.Settings{Folder: h.x.libs, Dir: h.x.dir, Config: h.x.thinking.Local})
	if err != nil {
		return
	}
	// A first request costs 70-150 ms more, so it is made now.
	voice.Say(ctx, server.Client(), "Hi.", func([]byte) {})
	h.talk.SetVoice(server.Client())
	<-server.Ended
	h.talk.SetVoice(nil)
}

// failed is the event "hearing" for err, as a word the app can show.
func failed(err error) map[string]any {
	var why *words.Word
	if !errors.As(err, &why) {
		why = &words.Word{Key: "voice.not_ready", Args: words.Args{"why": err.Error()}}
	}
	return map[string]any{"state": "failed", "why": why}
}

// ask asks a turn talk heard, as the composer's send does.
func (h *hearing) ask(chat, text string) error {
	_, err := h.x.chats.Send(h.x.ctx, chat, text, "")
	return err
}

// stop stops chat's turn, as the person asked out loud.
func (h *hearing) stop(chat string) {
	h.x.chats.Stop(h.x.ctx, chat)
}

// playFile hears a recording as if from the mic, at the pace it was said,
// then a moment of quiet to end the turn.
func (h *hearing) playFile(path string) error {
	pcm, err := sound.Read(path, voice.Rate)
	if err != nil {
		return &words.Word{Key: "voice.cant_play", Args: words.Args{"why": err.Error()}}
	}
	h.mu.Lock()
	h.playing, h.fresh, h.wakeAgain = true, true, true
	h.mu.Unlock()
	c := h.x.voice
	pcm = append(pcm, make([]float32, int(c.FileQuietSeconds*voice.Rate))...)
	go func() {
		piece := int(c.FilePieceSeconds * voice.Rate)
		tick := time.NewTicker(time.Duration(c.FilePieceSeconds * float64(time.Second)))
		defer tick.Stop()
		for i := 0; i < len(pcm) && h.x.ctx.Err() == nil; i += piece {
			h.push(pcm[i:min(i+piece, len(pcm))])
			<-tick.C
		}
		h.mu.Lock()
		h.playing = false
		h.mu.Unlock()
	}()
	return nil
}

// tell tells the app what changed of the chats, and talk, which speaks
// their replies.
func (x *Xenon) tell(topic string, v any) {
	body, _ := json.Marshal(v)
	x.host.Event(topic, string(body))
	x.hearing.talk.Told(topic, body)
}
