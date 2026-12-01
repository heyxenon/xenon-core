package voice

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tailscale/hujson"

	"github.com/heyxenon/xenon/libxenon/internal/sound"
)

// config is xenon.jsonc's "voice".
func config(t *testing.T) Config {
	var c struct{ Voice Config }
	jsonc(t, &c)
	return c.Voice
}

// jsonc reads xenon.jsonc into v.
func jsonc(t *testing.T, v any) {
	body, err := os.ReadFile("../xenon.jsonc")
	if err == nil {
		body, err = hujson.Standardize(body)
	}
	if err == nil {
		err = json.Unmarshal(body, v)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// openEars opens hearing from XENON_VOICE, a folder it downloads the parts
// into first, with the libraries in XENON_VOICE_LIBS, or skips the test.
func openEars(t *testing.T, lowEnd bool) *Ears {
	dir := os.Getenv("XENON_VOICE")
	if dir == "" {
		t.Skip("XENON_VOICE names no folder for hearing")
	}
	c := config(t)
	start := time.Now()
	if err := Get(t.Context(), dir, c.Hearing(lowEnd), func(int) {}); err != nil {
		t.Fatal(err)
	}
	e, err := OpenEars(c, dir, os.Getenv("XENON_VOICE_LIBS"), lowEnd)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("hearing opened in %v", time.Since(start).Round(time.Millisecond))
	t.Cleanup(e.Close)
	return e
}

// TestHearsWhatWasSaid plays the clips in XENON_CLIPS (old xenon's, with
// utts.json) through voice detection and speech to text in 20 ms pieces,
// and logs the word error rate as old xenon scored it, and how long after
// the speech ended each line was ready.
func TestHearsWhatWasSaid(t *testing.T) {
	const piece = Rate / 50
	dir := os.Getenv("XENON_CLIPS")
	if dir == "" {
		t.Skip("XENON_CLIPS names no clips")
	}
	e := openEars(t, false)
	var utts map[string]struct {
		Text      string
		SpeechOff float64 `json:"speech_off"`
	}
	body, err := os.ReadFile(filepath.Join(dir, "utts.json"))
	if err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(body, &utts)
	var errs, words int
	var lag []time.Duration
	var spent, heard time.Duration
	for clip, utt := range utts {
		pcm, err := sound.Read(filepath.Join(dir, clip+".wav"), Rate)
		if err != nil {
			continue
		}
		pcm = append(pcm, make([]float32, 3*Rate/2)...)
		e.Reset()
		var said []string
		var last time.Duration
		for i := 0; i < len(pcm); i += piece {
			start := time.Now()
			lines := e.Hear(pcm[i:min(i+piece, len(pcm))])
			took := time.Since(start)
			spent += took
			for _, l := range lines {
				if l.Done {
					said = append(said, l.Words)
					last = time.Duration(i+piece)*time.Second/Rate + took - time.Duration(utt.SpeechOff*float64(time.Second))
				}
			}
		}
		heard += time.Duration(len(pcm)) * time.Second / Rate
		ref := norm(utt.Text)
		errs, words = errs+distance(ref, norm(strings.Join(said, " "))), words+len(ref)
		lag = append(lag, last)
		t.Logf("%s: %q, line ready %v after speech end", clip, strings.Join(said, " | "), last.Round(time.Millisecond))
	}
	if words == 0 {
		t.Skip("no clip of utts.json is there")
	}
	slices.Sort(lag)
	t.Logf("WER %.1f%% (%d/%d words), line ready after speech end: median %v, max %v; hearing took %.3f of real time",
		100*float64(errs)/float64(words), errs, words, lag[len(lag)/2].Round(time.Millisecond), lag[len(lag)-1].Round(time.Millisecond), spent.Seconds()/heard.Seconds())
	if errs*10 > words {
		t.Errorf("WER over 10%%")
	}
}

var notWord = regexp.MustCompile(`[^a-z' ]`)

func norm(s string) []string {
	return strings.Fields(notWord.ReplaceAllString(strings.ToLower(s), " "))
}

func distance(ref, hyp []string) int {
	d := make([]int, len(hyp)+1)
	for j := range d {
		d[j] = j
	}
	for i, a := range ref {
		prev := d[0]
		d[0] = i + 1
		for j, b := range hyp {
			cost := 1
			if a == b {
				cost = 0
			}
			prev, d[j+1] = d[j+1], min(d[j+1]+1, d[j]+1, prev+cost)
		}
	}
	return d[len(hyp)]
}
