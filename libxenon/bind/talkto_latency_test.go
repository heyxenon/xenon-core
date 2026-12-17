package bind

import (
	"os"
	"testing"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/nettest"
	"github.com/heyxenon/xenon-core/libxenon/internal/sound"
	"github.com/heyxenon/xenon-core/libxenon/voice"
)

// TestTalkToLatency plays the recording in XENON_SPEECH, once into a device
// and once into a phone that talks to it, with the models in XENON_VOICE, and
// logs how long after the first sound each finishes hearing it. The sound
// goes nowhere.
func TestTalkToLatency(t *testing.T) {
	dir, libs, file := os.Getenv("XENON_VOICE"), os.Getenv("XENON_VOICE_LIBS"), os.Getenv("XENON_SPEECH")
	if dir == "" || libs == "" || file == "" {
		t.Skip("XENON_VOICE, XENON_VOICE_LIBS and XENON_SPEECH name no models and recording")
	}
	mac, macApp, _ := onThisDevice(t)
	ears, err := voice.OpenEars(mac.voice, dir, libs, false)
	if err != nil {
		t.Fatal(err)
	}
	mac.hearing.mu.Lock()
	mac.hearing.ears = ears
	mac.hearing.mu.Unlock()
	phone, phoneApp := aPhone(t)
	phoneEnd, macEnd := nettest.NewLoop(t, "phone", "mac")
	phone.hearing.join(phoneEnd)
	mac.hearing.join(macEnd)
	pcm, err := sound.Read(file, voice.Rate)
	if err != nil {
		t.Fatal(err)
	}
	speech := time.Duration(len(pcm)) * time.Second / voice.Rate

	var here, there time.Duration
	for range 2 { // the first of each warms the models up
		here = playIn(t, mac, macApp, "here", file)
		there = playIn(t, phone, phoneApp, "there", file)
		for mac.hearing.guest.Load() != nil { // the mac is done with the phone
			time.Sleep(10 * time.Millisecond)
		}
	}
	t.Logf("%v of speech is heard %v after it starts on the device, %v after on a phone talking to it: %v more", speech.Round(time.Millisecond), here, there, (there - here).Round(time.Millisecond))
}

// playIn talks in a new chat of x, plays file into it, and says how long
// after its start the line was heard.
func playIn(t *testing.T, x *Xenon, app interface{ heardAt() <-chan time.Time }, chat, file string) time.Duration {
	t.Helper()
	call(t, x, "hearing", `{"anyone":true}`)
	call(t, x, "talk", `{"chat":"`+chat+`","on":true}`)
	start := time.Now()
	call(t, x, "hear_file", `{"path":"`+file+`"}`)
	took := heardAfter(t, app.heardAt(), start)
	call(t, x, "talk", `{"chat":"`+chat+`","on":false}`)
	return took
}

func heardAfter(t *testing.T, heard <-chan time.Time, start time.Time) time.Duration {
	t.Helper()
	select {
	case at := <-heard:
		return at.Sub(start).Round(time.Millisecond)
	case <-time.After(60 * time.Second):
		t.Fatal("the line was never heard")
		return 0
	}
}
