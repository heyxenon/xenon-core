package bind

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/heyxenon/xenon/libxenon/internal/sound"
	"github.com/heyxenon/xenon/libxenon/internal/sqlite"
	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/thinking/local"
	"github.com/heyxenon/xenon/libxenon/voice"
)

// hearing is the Go end of the mic: the app hands it the sound, and it
// hears "Hey xenon" while wake is on, the owner's voice while teaching, and
// the person's turns while talk is on.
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
	cancelsEcho bool   // the app's mic cancels the echo of xenon's voice
	micOff      func() // closes the mic Go opened itself, on desktops
	micCancels  bool   // and that mic cancels the echo of xenon's voice

	anyone   bool // the owner check is off
	teaching bool
	owner    voice.Owner // how the owner's voice sounds, as taught

	natural    bool               // xenon speaks in the natural voice, not the device's own
	voiceOff   context.CancelFunc // stops the natural voice; nil while it doesn't run
	voiceEnded chan struct{}      // closed once the last natural voice has ended
}

func newHearing(x *Xenon) *hearing {
	h := &hearing{x: x, frames: make(chan []float32, x.voice.MicQueue), owner: voice.NewOwner(x.voice.Owner)}
	h.talk = &voice.Talk{Ask: h.ask, Stop: h.stop, Tell: x.send, Speech: x.host.Speech, Played: x.host.Played, Behind: h.behind, Owns: h.owns, Ahead: x.ahead, Config: x.voice}
	if body, err := os.ReadFile(h.ownerFile()); err == nil {
		json.Unmarshal(body, &h.owner)
	}
	go h.run()
	return h
}

// ownerFile keeps the owner's voice, as taught.
func (h *hearing) ownerFile() string { return filepath.Join(h.x.dir, "owner.json") }

// Hear takes the next sound from the mic: 16 kHz mono float32
// little-endian samples, best 100-200 ms at a time. The app calls it from
// one thread while the mic is open: while wake, teach or talk is on. It
// returns at once.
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
	case "hearing": // {"wake":true,"chat":"…","cancelsEcho":true,"anyone":false,"natural":false}: the wake word, the chat on screen a wake talks in, whether the app's mic cancels the echo of xenon's voice, whether anyone's voice is answered, and whether xenon speaks in the natural voice; told each time the mic opens
		return with(h.set)
	case "teach": // {"on":true} starts over: "Hey xenon" Phrases times, then Sentences read out, each told in "taught"; answers how many of each, and of all, for the app's steps
		return answering(func(a struct{ On bool }) (map[string]int, error) {
			h.mu.Lock()
			if h.teaching = a.On; a.On {
				h.owner = voice.NewOwner(h.x.voice.Owner)
				h.tellOwner()
			}
			h.mu.Unlock()
			h.ready()
			c := h.x.voice.Owner
			return map[string]int{"phrases": c.Phrases, "sentences": c.Sentences, "of": c.Phrases + c.Sentences}, nil
		})
	case "talk": // {"chat":"…","on":true}, the mic button; chat "" starts one, which the event "talk" names
		return with(func(a struct {
			Chat string
			On   bool
		}) error {
			h.mu.Lock()
			refused := a.On && !h.anyone && !h.owner.Taught()
			h.mu.Unlock()
			if refused {
				return &words.Word{Key: "voice.teach_first"}
			}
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

// hearingCall is the call "hearing".
type hearingCall struct {
	Wake, CancelsEcho, Anyone, Natural bool
	Chat                               string
}

// set answers the call "hearing". With the owner check on, the wake word
// stays off until the owner's voice is taught.
func (h *hearing) set(a hearingCall) error {
	h.mu.Lock()
	refused := a.Wake && !a.Anyone && !h.owner.Taught()
	h.wake, h.chat, h.cancelsEcho, h.anyone, h.wakeAgain = a.Wake && !refused, a.Chat, a.CancelsEcho, a.Anyone, true
	h.natural = a.Natural
	h.useVoice()
	h.tellOwner()
	h.mu.Unlock()
	h.ready()
	if refused {
		return &words.Word{Key: "voice.teach_first"}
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

// useMic opens the mic while wake, teach or talk is on, or closes it, where
// the Host opens it for Go: the desktops, whose apps have no sound code.
func (h *hearing) useMic() {
	mic, ok := h.x.host.(interface {
		Listen(hear func(pcm []byte)) (stop func(), cancelsEcho bool, err error)
	})
	if !ok {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	switch wanted := h.wake || h.teaching || h.talk.On() != ""; {
	case wanted && h.micOff == nil:
		off, cancels, err := mic.Listen(h.x.Hear)
		if err != nil {
			h.x.send("hearing", failed(said(err, "voice.not_ready")))
			return
		}
		h.micOff, h.micCancels = off, cancels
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

// hear hears the next sound: the wake word, and the person's turn; while
// teaching, "Hey xenon" until the phrases are taught, then the sentences
// read out.
func (h *hearing) hear(pcm []float32) {
	h.mu.Lock()
	ears, fresh, wakeAgain, cancelsEcho, anyone := h.ears, h.fresh, h.wakeAgain, h.cancelsEcho || h.micCancels, h.anyone
	teach := h.teaching && !h.owner.Taught()
	reading := teach && h.owner.Reading() > 0
	wake := h.wake || teach && !reading
	h.fresh, h.wakeAgain = false, false
	h.mu.Unlock()
	listen := h.talk.Tick(cancelsEcho) || reading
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
	ears.CheckAt = 0 // thresholds.json's
	if !anyone {
		ears.CheckAt = h.x.voice.Owner.CheckerScore
	}
	heard, err := ears.Hear(pcm, listen, wake)
	if err != nil {
		h.x.send("hearing", failed(&words.Word{Key: "voice.stopped_hearing", Args: words.Args{"why": err.Error()}}))
		return
	}
	readOut := int(h.x.voice.Owner.ReadOutSeconds * voice.Rate)
	for _, hd := range heard {
		switch {
		case hd.Woke != nil:
			h.woke(ears, hd)
		case !reading:
			h.heard(hd)
		case hd.Done && len(hd.Sound) >= readOut:
			h.teachTake(ears.Voice(hd.Sound), true)
		}
	}
}

// woke takes "Hey xenon": while teaching, as a take of the owner's voice;
// otherwise, said by the owner, or by anyone with the check off or nobody
// taught, it starts talk in the chat on screen, or a new one, and hears
// what was said right after it. One said over xenon's own voice is that
// voice heard back.
func (h *hearing) woke(ears *voice.Ears, hd voice.Heard) {
	if h.talk.Overlaps(hd.Ago) {
		return
	}
	h.mu.Lock()
	chat, teaching, checks, owner := h.chat, h.teaching, h.checks(), h.owner
	h.mu.Unlock()
	if teaching {
		h.teachTake(ears.Voice(hd.Woke), false)
		return
	}
	if checks {
		if owns, alike := owner.Woke(ears.Voice(hd.Woke)); !owns {
			h.notOwner("wake", alike)
			return
		}
	}
	h.x.send("woke", map[string]string{"chat": h.talk.Woke(chat, hd.Woke)})
	for _, after := range ears.AfterWake() {
		h.heard(after)
	}
}

// heard tells the app and talk the words heard.
func (h *hearing) heard(hd voice.Heard) {
	h.x.send("heard", map[string]any{"words": hd.Words, "done": hd.Done})
	h.talk.Heard(hd)
}

// checks says whether turns are checked for the owner's voice: the check
// is on and the owner taught. h.mu is held.
func (h *hearing) checks() bool { return !h.anyone && h.owner.Taught() }

// owns says whether a turn's sound, from its wake phrase, is the owner's
// voice, telling the app "not_owner" when it isn't.
func (h *hearing) owns(sound []float32) bool {
	h.mu.Lock()
	ears, checks, owner := h.ears, h.checks(), h.owner
	h.mu.Unlock()
	if !checks || ears == nil {
		return true
	}
	owns, alike := owner.Asked(ears.Voice(sound))
	if !owns {
		h.notOwner("turn", alike)
	}
	return owns
}

// notOwner tells the app, and the log, that a wake or a turn wasn't the
// owner's voice, and how alike it was.
func (h *hearing) notOwner(what string, alike float32) {
	log.Printf("voice: a %s not in the owner's voice, %.2f alike", what, alike)
	h.x.send("not_owner", map[string]float32{"score": alike})
}

// teachTake keeps a take of the owner's voice, a "Hey xenon" or a sentence
// read out, in owner.json, and tells the app how far teaching is: "read",
// the sentence to read out next, once the phrases are taught.
func (h *hearing) teachTake(take []float32, sentence bool) {
	h.mu.Lock()
	if !h.teaching || !h.owner.Learn(take, sentence) {
		h.mu.Unlock()
		return
	}
	o, c := h.owner, h.x.voice.Owner
	body, err := json.Marshal(o)
	h.tellOwner()
	h.mu.Unlock()
	taught := map[string]any{"takes": len(o.Phrase) + len(o.Sentence), "of": c.Phrases + c.Sentences}
	if n := o.Reading(); n > 0 {
		taught["read"] = &words.Word{Key: fmt.Sprintf("voice.read_%d", n)}
	}
	if err == nil {
		err = os.WriteFile(h.ownerFile(), body, 0o600)
	}
	if err != nil {
		taught["why"] = &words.Word{Key: "voice.not_kept", Args: words.Args{"why": err.Error()}}
	}
	h.x.send("taught", taught)
}

// tellOwner tells the app whether the owner's voice is taught, and how
// many takes of it are kept. h.mu is held.
func (h *hearing) tellOwner() {
	o, c := h.owner, h.x.voice.Owner
	h.x.send("owner", map[string]any{"taught": o.Taught(), "takes": len(o.Phrase) + len(o.Sentence), "of": c.Phrases + c.Sentences})
}

// open gets hearing ready in the background, downloading it the first
// time, then the natural voice if it is on. If hearing fails, it says so
// once, and tries again when a call asks for it. A desktop that can't speak
// in its own voice says so once hearing is ready, unless the natural voice
// speaks instead.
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
			h.x.send("hearing", failed(said(err, "voice.not_ready")))
			return
		}
		h.x.send("hearing", map[string]string{"state": "ready"})
		if mouth, ok := h.x.host.(interface{ Speaks() error }); ok && !h.natural {
			if err := mouth.Speaks(); err != nil {
				h.x.send("hearing", failed(&words.Word{Key: "voice.cant_speak", Args: words.Args{"why": err.Error()}}))
			}
		}
		h.useVoice()
	}()
}

func (h *hearing) openEars() (*voice.Ears, error) {
	lowEnd := h.x.voice.LowEnd()
	if err := voice.Get(h.x.ctx, h.x.dir, h.x.voice.Hearing(lowEnd), h.gettingReady); err != nil {
		return nil, err
	}
	return voice.OpenEars(h.x.voice, h.x.dir, h.x.libs, lowEnd)
}

// gettingReady tells the app how far a download of hearing or the natural
// voice is.
func (h *hearing) gettingReady(percent int) {
	h.x.send("hearing", map[string]any{"state": "getting_ready", "percent": percent})
}

// useVoice starts the natural voice while it is on and hearing is ready,
// or stops it, which ends its llama-server and frees its memory. A new one
// waits for the one before to end, as both listen on voice.sock. The iPhone
// speaks in its own voice for now (owner, 2026-11-29). h.mu is held.
func (h *hearing) useVoice() {
	switch wanted := h.natural && h.ears != nil && runtime.GOOS != "ios"; {
	case wanted && h.voiceOff == nil:
		ctx, off := context.WithCancel(h.x.ctx)
		before, ended := h.voiceEnded, make(chan struct{})
		h.voiceOff, h.voiceEnded = off, ended
		go func() {
			defer close(ended)
			if before != nil {
				<-before
			}
			h.naturalVoice(ctx)
		}()
	case !wanted && h.voiceOff != nil:
		h.voiceOff()
		h.voiceOff = nil
	}
}

// naturalVoice downloads Pocket TTS, runs it on a llama-server of its own
// until ctx ends, and has talk speak with it; the device voice speaks until
// then, and again once it ends. If it doesn't start, or ends by itself, the
// app is told the device voice speaks instead.
func (h *hearing) naturalVoice(ctx context.Context) {
	server, err := h.startVoice(ctx)
	if err == nil {
		h.x.send("hearing", map[string]string{"state": "ready"}) // after a download's progress
		// A first request costs 70-150 ms more, so it is made now.
		voice.Say(ctx, server.Client(), "Hi.", func([]byte) {})
		h.talk.SetVoice(server.Client())
		<-server.Ended
		h.talk.SetVoice(nil)
		err = server.Why()
	}
	if ctx.Err() == nil {
		log.Printf("voice: the natural voice stopped: %v", err)
		why := noSpace(err)
		if why == nil {
			why = &words.Word{Key: "voice.no_natural"}
		}
		h.x.send("hearing", map[string]any{"state": "failed", "why": why, "natural": true})
	}
}

// startVoice downloads Pocket TTS, telling the app how far along it is,
// and starts its llama-server.
func (h *hearing) startVoice(ctx context.Context) (*local.Server, error) {
	parts := h.x.voice.NaturalVoice.Model.Parts()
	if err := voice.Get(ctx, h.x.dir, parts, h.gettingReady); err != nil {
		return nil, err
	}
	files := local.Files{Model: parts[0].Path(h.x.dir), Picture: parts[1].Path(h.x.dir)}
	return local.StartVoice(ctx, files, h.x.voice.NaturalVoice.Voice, local.Settings{Folder: h.x.libs, Dir: h.x.dir, Config: h.x.thinking.Local})
}

// noSpace is the word for a full disk if err is one, else nil.
func noSpace(err error) *words.Word {
	var why *words.Word
	if errors.As(sqlite.Full(err), &why) && why.Key == "common.no_space" {
		return why
	}
	return nil
}

// said is err as a word the app can show: its own word, a full disk, or the
// plain word key; the error itself, which can hold paths, goes to the log.
func said(err error, key string) *words.Word {
	var why *words.Word
	if why = noSpace(err); why != nil || errors.As(err, &why) {
		return why
	}
	log.Printf("voice: %s: %v", key, err)
	return &words.Word{Key: key}
}

// failed is the event "hearing" for why.
func failed(why *words.Word) map[string]any {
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
