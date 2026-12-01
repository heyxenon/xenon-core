package voice

import (
	"context"
	"encoding/json"
	"net/http"
	"unicode/utf8"
)

// Told takes an event the app is told about the chats: the "turn" and
// "step" of a reply in talk's chat are what it speaks.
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
		t.aloud, t.reply = true, ""
	case topic == "turn":
		if t.aloud {
			t.speak(true)
		}
		t.aloud = false
	case t.aloud:
		for _, p := range news.Parts {
			if !p.Thought {
				t.reply += p.Text
			}
		}
		t.speak(false)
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

// say has a piece of the reply said: in the natural voice once it is
// ready, and until then in the device's own voice, through the event
// "speak". t.mu is held.
func (t *Talk) say(piece string) {
	if piece = Speakable(piece); piece == "" {
		return
	}
	if t.voiceNow() == nil {
		t.said += int64(utf8.RuneCountInString(piece))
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
		made := false
		t.mu.Unlock()
		err := Say(ctx, voice, piece, func(pcm []byte) {
			t.mu.Lock()
			defer t.mu.Unlock()
			if ctx.Err() == nil {
				t.said += int64(len(pcm) / 4)
				t.Speech(pcm)
				made = true
			}
		})
		t.mu.Lock()
		if err != nil && ctx.Err() == nil {
			t.voice = nil
			if !made {
				t.queue = append([]string{piece}, t.queue...)
			}
		}
	}
	rest := t.queue
	t.queue, t.saying = nil, false
	for _, piece := range rest {
		t.say(piece)
	}
}

// speaking says whether the person is still hearing what xenon said, or
// will. t.mu is held.
func (t *Talk) speaking() bool {
	return t.saying || len(t.queue) > 0 || t.Played() < t.said
}

// Hush stops what xenon says, as the Stop button does.
func (t *Talk) Hush() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.hush()
}

// hush stops what xenon says, and the rest of the reply. t.mu is held.
func (t *Talk) hush() {
	t.aloud, t.reply, t.said, t.queue = false, "", 0, nil
	if t.hushed != nil {
		t.hushed()
	}
	t.ctx, t.hushed = nil, nil
	t.Tell("hush", map[string]string{})
}
