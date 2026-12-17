package bind

import (
	"context"
	"crypto/rand"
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

	"github.com/heyxenon/xenon-core/libxenon/internal/sound"
	"github.com/heyxenon/xenon-core/libxenon/internal/sqlite"
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/thinking/local"
	"github.com/heyxenon/xenon-core/libxenon/voice"
	"github.com/heyxenon/xenon-core/libxenon/voice/talkto"
)

// hearing is the Go end of the mic: the app hands it the sound, and it
// hears "Hey xenon" while wake is on, the owner's voice while teaching, and
// the person's turns while talk is on.
type hearing struct {
	x      *Xenon
	frames chan []float32
	busy   atomic.Bool // hearing sound now
	talk   *voice.Talk
	caller *talkto.Caller               // talks to the device that answers the chats, while the person talks to it
	guest  atomic.Pointer[talkto.Guest] // the device talking to this one, if any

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

	guestOwner voice.Owner // how the guest's owner sounds, as its mic hears it

	natural    bool               // xenon speaks in the natural voice, not the device's own
	voiceOff   context.CancelFunc // stops the natural voice; nil while it doesn't run
	voiceEnded chan struct{}      // closed once the last natural voice has ended
}

func newHearing(x *Xenon) *hearing {
	h := &hearing{x: x, frames: make(chan []float32, x.voice.MicQueue), owner: voice.NewOwner(x.voice.Owner)}
	h.talk = &voice.Talk{Ask: h.ask, Stop: h.stop, Tell: h.tell, Speech: h.speech, Played: h.played, Behind: h.behind, Owns: h.owns, Ahead: x.ahead, Config: x.voice}
	if body, err := os.ReadFile(h.ownerFile()); err == nil {
		_ = json.Unmarshal(body, &h.owner)
	}
	h.caller = &talkto.Caller{Config: x.voice.TalkTo, Event: x.host.Event, Speech: x.host.Speech, Played: x.host.Played, Failed: h.talkFailed, Label: x.label}
	go h.run()
	return h
}

// join lets this device talk to another that answers its chats, and hear
// one that talks to it, over link. Call it before the link is served.
func (h *hearing) join(link talkto.Link) {
	h.caller.Link = link
	h.caller.Join()
	(&talkto.Listener{Link: link, Host: h, Config: h.x.voice.TalkTo}).Join()
}

// tell tells the app what happened, or the device whose sound this device
// is hearing.
func (h *hearing) tell(topic string, v any) {
	if g := h.guest.Load(); g != nil {
		g.Tell(topic, v)
		return
	}
	h.x.send(topic, v)
}

// speech plays the natural voice here, or on the device it speaks to.
func (h *hearing) speech(pcm []byte) {
	if g := h.guest.Load(); g != nil {
		g.Speech(pcm)
		return
	}
	h.x.host.Speech(pcm)
}

// played is how much of xenon's voice the person has heard, here or on the
// device they talk from.
func (h *hearing) played() int64 {
	if g := h.guest.Load(); g != nil {
		return g.Played()
	}
	return h.x.host.Played()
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
	if !playing && x.hearing.guest.Load() == nil {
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
			if a.On && h.guest.Load() != nil {
				return &words.Word{Key: "voice.peer_busy", Args: words.Args{"device": h.x.label(h.x.deviceName())}}
			}
			var err error
			if device := h.remoteDevice(); device != "" {
				if a.Chat == "" {
					a.Chat = rand.Text() // named here, as the talk's events and its end name it
				}
				err = h.talkTo(device, a.Chat, a.On, false)
			} else {
				h.talk.Set(a.Chat, a.On)
			}
			h.mu.Lock()
			h.fresh = true
			h.mu.Unlock()
			h.ready()
			return err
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
	h.mu.Lock()
	defer h.mu.Unlock()
	h.setMic(h.guest.Load() == nil && (h.wake || h.teaching || h.talk.On() != "" || h.caller.On()))
}

// setMic opens or closes the mic where the Host opens it for Go. h.mu is held.
func (h *hearing) setMic(wanted bool) {
	mic, ok := h.x.host.(interface {
		Listen(hear func(pcm []byte)) (stop func(), cancelsEcho bool, err error)
	})
	if !ok {
		return
	}
	switch {
	case wanted && h.micOff == nil:
		off, cancels, err := mic.Listen(h.x.Hear)
		if err != nil {
			h.tell("hearing", failed(said(err, "voice.not_ready")))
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
	ears, fresh, wakeAgain, cancelsEcho := h.ears, h.fresh, h.wakeAgain, h.cancelsEcho || h.micCancels
	anyone, _ := h.whose()
	guest := h.guest.Load()
	if guest != nil {
		cancelsEcho = guest.CancelsEcho
	}
	teach := guest == nil && h.teaching && !h.owner.Taught()
	reading := teach && h.owner.Reading() > 0
	wake := guest == nil && (h.wake || teach && !reading)
	h.fresh, h.wakeAgain = false, false
	h.mu.Unlock()
	listen := h.talk.Tick(cancelsEcho) || reading
	defer h.useMic() // a wake's talk may have ended
	if h.caller.On() {
		h.caller.Send(pcm)
		return
	}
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
		h.tell("hearing", failed(&words.Word{Key: "voice.stopped_hearing", Args: words.Args{"why": err.Error()}}))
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
	if device := h.remoteDevice(); device != "" {
		h.wokeRemote(device, chat, ears, hd)
		return
	}
	h.x.send("woke", map[string]string{"chat": h.talk.Woke(chat, hd.Woke)})
	for _, after := range ears.AfterWake() {
		h.heard(after)
	}
}

// heard tells the app and talk the words heard.
func (h *hearing) heard(hd voice.Heard) {
	h.tell("heard", map[string]any{"words": hd.Words, "done": hd.Done})
	if g := h.guest.Load(); g != nil && hd.Done {
		log.Printf("voice: heard a turn from %s", g.Device)
	}
	h.talk.Heard(hd)
}

// checks says whether turns are checked for the owner's voice: the check
// is on and the owner taught. h.mu is held.
func (h *hearing) checks() bool {
	anyone, owner := h.whose()
	return !anyone && owner.Taught()
}

// whose is the owner check in force: the guest's while one talks to this
// device, else this device's. h.mu is held.
func (h *hearing) whose() (anyone bool, owner voice.Owner) {
	if g := h.guest.Load(); g != nil {
		return g.Anyone, h.guestOwner
	}
	return h.anyone, h.owner
}

// owns says whether a turn's sound, from its wake phrase, is the owner's
// voice, telling the app "not_owner" when it isn't.
func (h *hearing) owns(sound []float32) bool {
	h.mu.Lock()
	_, owner := h.whose()
	ears, checks := h.ears, h.checks()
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
	h.tell("not_owner", map[string]float32{"score": alike})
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
			h.tell("hearing", failed(said(err, "voice.not_ready")))
			return
		}
		h.tell("hearing", map[string]string{"state": "ready"})
		if mouth, ok := h.x.host.(interface{ Speaks() error }); ok && !h.natural {
			if err := mouth.Speaks(); err != nil {
				h.tell("hearing", failed(&words.Word{Key: "voice.cant_speak", Args: words.Args{"why": err.Error()}}))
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
	h.tell("hearing", map[string]any{"state": "getting_ready", "percent": percent})
}

// useVoice starts the natural voice while it is on and hearing is ready,
// or stops it, which ends its llama-server and frees its memory. A new one
// waits for the one before to end, as both listen on voice.sock. The iPhone
// speaks in its own voice. h.mu is held.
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
		h.tell("hearing", map[string]string{"state": "ready"}) // after a download's progress
		// A first request costs 70-150 ms more, so it is made now.
		_ = voice.Say(ctx, server.Client(), "Hi.", func([]byte) {})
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
		h.tell("hearing", map[string]any{"state": "failed", "why": why, "natural": true})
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
	_ = h.x.chats.Stop(h.x.ctx, chat)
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

// remoteDevice is the device that answers the chats this one would, which
// hears the person instead of this one, or "" when this device does.
func (h *hearing) remoteDevice() string {
	if h.caller.Link == nil || h.x.thinksHere() {
		return ""
	}
	return h.x.answererName()
}

// talkTo starts a talk with device, which hears the person's sound and
// answers, or ends it. A wake's talk starts with the sound of the wake phrase.
func (h *hearing) talkTo(device, chat string, on, byWake bool) error {
	if !on {
		h.caller.Close()
		return nil
	}
	h.mu.Lock()
	h.setMic(true) // before the talk opens, which says whether the mic cancels the echo
	anyone, cancelsEcho := h.anyone, h.cancelsEcho || h.micCancels
	owner, _ := json.Marshal(h.owner)
	h.mu.Unlock()
	log.Printf("voice: streams the mic to %s", device)
	return h.caller.Open(device, talkto.Open{Chat: chat, Wake: byWake, Anyone: anyone, CancelsEcho: cancelsEcho, Owner: owner})
}

// wokeRemote takes "Hey xenon" as the start of a talk with device: it
// hears the wake phrase, and what was said after it.
func (h *hearing) wokeRemote(device, chat string, ears *voice.Ears, hd voice.Heard) {
	if chat == "" {
		chat = rand.Text() // named here, so the event "woke" can name it
	}
	if err := h.talkTo(device, chat, true, true); err != nil {
		h.tell("hearing", failed(said(err, "voice.not_ready")))
		return
	}
	h.x.send("woke", map[string]string{"chat": chat})
	h.caller.Send(ears.Since(hd.Ago))
}

// label is how the person knows device: its label, else its name.
func (x *Xenon) label(device string) string {
	if node, err := x.node(); err == nil {
		return node.Label(device)
	}
	return device
}

// talkFailed tells the app that its talk with another device ended by itself, and why.
func (h *hearing) talkFailed(chat string, why error) {
	h.x.send("hearing", failed(said(why, "voice.not_ready")))
	h.x.send("talk", map[string]any{"chat": chat, "on": false})
	h.useMic()
}

// Admit starts hearing a guest as if its sound came from this device's
// mic, unless this device is busy with its own person.
func (h *hearing) Admit(g *talkto.Guest) error {
	owner := voice.NewOwner(h.x.voice.Owner)
	_ = json.Unmarshal(g.Owner, &owner)
	admitted := false
	if h.talk.On() == "" && !h.caller.On() {
		h.mu.Lock()
		if admitted = h.guest.CompareAndSwap(nil, g); admitted {
			h.guestOwner, h.fresh = owner, true
		}
		h.mu.Unlock()
	}
	if !admitted {
		busy := &words.Word{Key: "voice.peer_busy", Args: words.Args{"device": h.x.label(h.x.deviceName())}}
		g.Tell("hearing", failed(busy))
		g.Tell("talk", map[string]any{"chat": g.Chat, "on": false}) // ends the caller's talk
		return busy
	}
	if g.Wake {
		h.talk.Woke(g.Chat, nil)
	} else {
		h.talk.Set(g.Chat, true)
	}
	h.ready()
	return nil
}

// Hear takes the guest's sound as if it came from the mic.
func (h *hearing) Hear(pcm []float32) { h.push(pcm) }

// Hush stops what xenon says, as the person's Stop button does.
func (h *hearing) Hush() { h.talk.Hush() }

// End ends the talk with the guest.
func (h *hearing) End() {
	h.talk.Set("", false)
	h.guest.Store(nil)
	h.mu.Lock()
	h.guestOwner, h.fresh = voice.Owner{}, true
	h.mu.Unlock()
	h.useMic()
}
