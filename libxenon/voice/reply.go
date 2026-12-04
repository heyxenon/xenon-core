package voice

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// said is a piece handed to the app, and its size as Played counts it.
type said struct {
	text   string
	size   int64 // samples of natural voice, or characters of device voice
	making bool  // the natural voice is still making it, so its size isn't known yet
}

// Told takes an event the app is told about the chats: the "turn" and
// "step" of a reply in talk's chat are what it speaks, and, once the person
// cut it off, what they missed.
func (t *Talk) Told(topic string, body []byte) {
	var news struct {
		Chat  string
		State string
		Parts []struct {
			Text    string
			Thought bool
		}
	}
	if topic != "turn" && topic != "step" || json.Unmarshal(body, &news) != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if news.Chat != t.chat || t.chat == "" {
		return
	}
	switch {
	case topic == "turn" && news.State == "running":
		t.writing, t.aloud, t.reply = true, true, ""
	case topic == "turn":
		if t.aloud {
			t.speak(true)
		}
		t.writing, t.aloud = false, false
	default:
		for _, p := range news.Parts {
			if !p.Thought {
				t.reply += p.Text
			}
		}
		if t.aloud {
			t.speak(false)
		}
	}
}

// speak says the pieces of the reply that are ready; all says the rest
// too, as the reply is written. t.mu is held.
func (t *Talk) speak(all bool) {
	for next := NextSpeakable(t.reply, t.speaking(), t.Config); next != ""; next = NextSpeakable(t.reply, t.speaking(), t.Config) {
		t.reply = t.reply[len(next):]
		t.say(next)
	}
	if all {
		t.say(t.reply)
		t.reply = ""
	}
}

// say has a piece of the reply said: in the natural voice while it is set,
// and otherwise in the device's own voice, through the event "speak". t.mu
// is held.
func (t *Talk) say(piece string) {
	if piece = Speakable(piece); piece == "" {
		return
	}
	t.turn.Spoke(piece, time.Now())
	defer t.speaking() // tells the app it speaks
	if t.voiceNow() == nil {
		t.said = append(t.said, said{text: piece, size: int64(utf8.RuneCountInString(piece))})
		t.Tell("speak", map[string]string{"text": piece})
		return
	}
	t.queue = append(t.queue, piece)
	if t.ctx == nil {
		t.ctx, t.hushed = context.WithCancel(context.Background())
	}
	if !t.saying {
		t.saying = true
		go t.sayQueue()
	}
}

// SetVoice has the natural voice speak, from the first piece said once the
// person heard all the device voice said, never cutting it off; nil goes
// back to the device voice.
func (t *Talk) SetVoice(voice *http.Client) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.next = voice; voice == nil {
		t.voice = nil
	}
}

// voiceNow is the natural voice to speak in now, or nil. t.mu is held.
func (t *Talk) voiceNow() *http.Client {
	if t.next != nil && !t.speaking() {
		t.voice, t.next = t.next, nil
	}
	return t.voice
}

// sayQueue says the queued pieces in the natural voice, one after the
// other, handing the app its sound as it is made. If the natural voice
// fails, the device voice says the rest, from the piece it failed on if
// none of that was made.
func (t *Talk) sayQueue() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(t.queue) > 0 && t.voice != nil {
		piece, ctx, voice := t.queue[0], t.ctx, t.voice
		t.queue = t.queue[1:]
		t.said = append(t.said, said{text: piece, making: true})
		at := len(t.said) - 1
		t.mu.Unlock()
		err := Say(ctx, voice, piece, func(pcm []byte) {
			t.mu.Lock()
			defer t.mu.Unlock()
			if ctx.Err() == nil {
				t.said[at].size += int64(len(pcm) / 4)
				t.Speech(pcm)
			}
		})
		t.mu.Lock()
		if ctx.Err() != nil { // hushed: the pieces said since are new
			continue
		}
		t.said[at].making = false
		if err != nil {
			t.voice = nil
			if t.said[at].size == 0 {
				t.queue = append([]string{piece}, t.queue...)
			}
		}
	}
	rest := t.queue
	t.queue, t.saying = nil, false
	for _, piece := range rest {
		t.say(piece)
	}
	t.speaking() // hushed, it tells the app it stopped
}

// speaking says whether the person is still hearing what xenon said, or
// will, keeps when its voice, and its echo, end, and tells the app
// "speaking" as that changes. t.mu is held.
func (t *Talk) speaking() bool {
	var made int64
	for _, s := range t.said {
		made += s.size
	}
	on := t.saying || len(t.queue) > 0 || t.Played() < made
	if on {
		t.quietFrom = time.Now().Add(seconds(t.Config.EchoTailSeconds))
	}
	if on != t.spoke {
		t.spoke = on
		t.Tell("speaking", map[string]bool{"on": on})
	}
	return on
}

// echoing says whether xenon's voice, or its echo, may be heard now. t.mu
// is held.
func (t *Talk) echoing() bool {
	return t.speaking() || time.Now().Before(t.quietFrom)
}

// Hush stops what xenon says, as the Stop button does.
func (t *Talk) Hush() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.hush(false)
}

// hush stops what xenon says, and the rest of the reply. cut keeps what the
// person didn't hear, and that they cut the reply off, for their next ask.
// t.mu is held.
func (t *Talk) hush(cut bool) {
	if cut {
		t.missed = strings.TrimSpace(t.missed + " " + t.unheard())
		t.cutOff = t.cutOff || t.aloud
	}
	t.aloud, t.said, t.queue = false, nil, nil
	if t.hushed != nil {
		t.hushed()
	}
	t.ctx, t.hushed = nil, nil
	t.Tell("hush", map[string]string{})
	t.speaking()
}

// unheard is what the person hasn't heard of what xenon said since the last
// hush, from the word being said. Of a piece the natural voice is still
// making, how much is left isn't known, so all of it is unheard. t.mu is
// held.
func (t *Talk) unheard() string {
	at := t.Played()
	var rest []string
	for _, s := range t.said {
		switch {
		case s.making:
			rest = append(rest, s.text)
		case at >= s.size:
			at -= s.size
		default:
			rest = append(rest, unheardOf(s.text, at, s.size))
			at = 0
		}
	}
	return strings.Join(append(rest, t.queue...), " ")
}

// unheardOf is the part of text not heard at at of size, from the word
// being said.
func unheardOf(text string, at, size int64) string {
	if at <= 0 {
		return text
	}
	cut := int(int64(len(text)) * at / size)
	return text[strings.LastIndexByte(text[:cut], ' ')+1:]
}
