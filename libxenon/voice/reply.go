package voice

import (
	"encoding/json"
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

// say has the app say a piece of the reply in the device's own voice,
// through the event "speak". t.mu is held.
func (t *Talk) say(piece string) {
	if piece = Speakable(piece); piece == "" {
		return
	}
	t.said += int64(utf8.RuneCountInString(piece))
	t.Tell("speak", map[string]string{"text": piece})
}

// speaking says whether the person is still hearing what xenon said.
// t.mu is held.
func (t *Talk) speaking() bool { return t.Played() < t.said }

// Hush stops what xenon says, as the Stop button does.
func (t *Talk) Hush() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.hush()
}

// hush stops what xenon says, and the rest of the reply. t.mu is held.
func (t *Talk) hush() {
	t.aloud, t.reply, t.said = false, "", 0
	t.Tell("hush", map[string]string{})
}
