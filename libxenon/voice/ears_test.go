package voice

import (
	"bufio"
	"encoding/json"
	"math"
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

// TestWakeMatchesTheReference plays the wake models' test clips in
// XENON_WAKE and checks every detector score, the first frames and each
// checked fire against the reference run that came with the models, and
// against one of the low-end detector (.low_end.expected.json).
func TestWakeMatchesTheReference(t *testing.T) {
	if os.Getenv("XENON_WAKE") == "" {
		t.Skip("XENON_WAKE names no folder of the wake models' test clips")
	}
	for _, lowEnd := range []bool{false, true} {
		t.Run(map[bool]string{false: "detector", true: "low-end detector"}[lowEnd], func(t *testing.T) {
			e := openEars(t, lowEnd)
			wakeMatches(t, e, map[bool]string{false: ".expected.json", true: ".low_end.expected.json"}[lowEnd])
			pcm, err := sound.Read(filepath.Join(os.Getenv("XENON_WAKE"), "test_clips", "missed_piper_0000443.wav"), Rate)
			if err != nil {
				t.Fatal(err)
			}
			const times = 30
			cpu := cpuTime()
			for range times {
				e.wake.reset()
				for i := 0; i+step <= len(pcm); i += step {
					e.wake.hear(pcm[i : i+step])
				}
			}
			t.Logf("front end and detector: %.1f ms of CPU per second of sound", float64((cpuTime()-cpu).Microseconds())/1000/(times*float64(len(pcm))/Rate))
		})
	}
}

func wakeMatches(t *testing.T, e *Ears, expected string) {
	clips, _ := filepath.Glob(filepath.Join(os.Getenv("XENON_WAKE"), "test_clips", "*.wav"))
	if len(clips) == 0 {
		t.Fatal("no test clips next to the wake models")
	}
	t.Logf("detector %s, thresholds %+v", e.wake.thr.Stage1.Model, e.wake.thr)
	for _, clip := range clips {
		var want struct {
			Logits []float32   `json:"stage1_logits"`
			Frames [][]float32 `json:"frames_head"`
			Events []struct {
				Step   int
				Stage1 float32
				Stage2 []float32
				Wake   bool
			}
		}
		body, err := os.ReadFile(strings.TrimSuffix(clip, ".wav") + expected)
		if err != nil {
			t.Skip(err)
		}
		json.Unmarshal(body, &want)
		pcm, err := sound.Read(clip, Rate)
		if err != nil {
			t.Fatal(err)
		}
		e.wake.reset()
		var logits []float32
		var fires []fire
		for i := 0; i+step <= len(pcm); i += step {
			f, err := e.wake.hear(pcm[i : i+step])
			if err != nil {
				t.Fatal(err)
			}
			logits, fires = append(logits, e.wake.logit.GetData()[0]), append(fires, f...)
		}
		worst := float32(0)
		for i := range min(len(logits), len(want.Logits)) {
			worst = max(worst, abs(logits[i]-want.Logits[i]))
		}
		frameWorst := float32(0)
		for i, f := range want.Frames {
			for j, v := range f {
				frameWorst = max(frameWorst, abs(e.wake.bands[i][j]-v))
			}
		}
		for range 15 { // a fire in the clip's last 0.3 s is checked once the sound after it comes
			f, err := e.wake.hear(make([]float32, step))
			if err != nil {
				t.Fatal(err)
			}
			fires = append(fires, f...)
		}
		name := filepath.Base(clip)
		t.Logf("%s: %d steps (want %d), worst score gap %.5f, worst band gap %.5f, fires %+v", name, len(logits), len(want.Logits), worst, frameWorst, fires)
		if len(logits) != len(want.Logits) || worst > 2e-3 || frameWorst > 1e-3 {
			t.Errorf("%s: the detector doesn't match the reference", name)
		}
		if len(fires) != len(want.Events) {
			t.Fatalf("%s: %d fires, the reference has %d", name, len(fires), len(want.Events))
		}
		for i, f := range fires {
			w := want.Events[i]
			gap := float32(0)
			for k := range w.Stage2 {
				gap = max(gap, abs(f.Checked[k]-w.Stage2[k]))
			}
			whole := len(f.Checked) == len(w.Stage2) // the reference checks only the windows that end in the clip
			t.Logf("%s: fire at step %d (want %d), score gap %.5f, worst checker gap %.5f, woke %v (want %v)", name, f.Step, w.Step, abs(f.Logit-w.Stage1), gap, f.Woke, w.Wake)
			if f.Step != w.Step || whole && f.Woke != w.Wake || len(f.Checked) < len(w.Stage2) || gap > 2e-3 {
				t.Errorf("%s: fire %+v, the reference has %+v (worst checker gap %.5f)", name, f, w, gap)
			}
		}
	}
}

// TestWakeLikeThePhones plays the phones' raw mic recordings in
// XENON_PLAYS, dump3-<phone>-raw*.f32, each of 20 "Hey xenon"s played to it,
// 100 ms at a time as the apps hand them over, and counts the wakes in each:
// the phones woke 16 of 20 times on the A33 and 19 on the S26.
func TestWakeLikeThePhones(t *testing.T) {
	dir := os.Getenv("XENON_PLAYS")
	if dir == "" {
		t.Skip("XENON_PLAYS names no folder of the phones' recordings")
	}
	want := map[string]int{"a33": 16, "s26": 19}
	for _, lowEnd := range []bool{false, true} {
		e := openEars(t, lowEnd)
		files, _ := filepath.Glob(filepath.Join(dir, "dump3-*-raw*.f32"))
		for _, f := range files {
			pcm, err := sound.Read(f, Rate)
			if err != nil {
				t.Fatal(err)
			}
			e.ResetWake()
			woke := 0
			for i := 0; i < len(pcm); i += Rate / 10 {
				heard, err := e.Hear(pcm[i:min(i+Rate/10, len(pcm))], false, true)
				if err != nil {
					t.Fatal(err)
				}
				for _, h := range heard {
					if h.Woke != nil {
						woke++
					}
				}
			}
			phone := strings.Split(filepath.Base(f), "-")[1]
			t.Logf("%s, %s: woke %d", filepath.Base(f), e.wake.thr.Stage1.Model, woke)
			if !lowEnd && woke != want[phone] {
				t.Errorf("%s woke %d times, the %s %d", filepath.Base(f), woke, phone, want[phone])
			}
		}
	}
}

// TestNoWakeInHoursOfSpeech plays XENON_LIBRI, LibriSpeech test-clean as
// 16 kHz WAVs with trans.tsv, through the wake word: nobody says
// "Hey xenon" there, so it must never wake. It logs the fires and the share
// of one core it took.
func TestNoWakeInHoursOfSpeech(t *testing.T) {
	dir := os.Getenv("XENON_LIBRI")
	if dir == "" {
		t.Skip("XENON_LIBRI names no LibriSpeech folder")
	}
	e := openEars(t, false)
	list, err := os.Open(filepath.Join(dir, "trans.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	defer list.Close()
	var clips []string
	for s := bufio.NewScanner(list); s.Scan(); {
		clips = append(clips, filepath.Join(dir, strings.Split(s.Text(), "\t")[0]))
	}
	slices.Sort(clips)
	e.wake.reset()
	var heard, spent, checks time.Duration
	var fires, wakes int
	cpu := cpuTime()
	for _, clip := range clips {
		pcm, err := sound.Read(clip, Rate)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(pcm); i += step {
			start := time.Now()
			f, err := e.wake.hear(pcm[i:min(i+step, len(pcm))])
			took := time.Since(start)
			if err != nil {
				t.Fatal(err)
			}
			spent += took
			if len(f) > 0 {
				checks += took
			}
			for _, x := range f {
				fires++
				if x.Woke {
					wakes++
					t.Logf("woke in %s: %+v", clip, x)
				}
			}
		}
		heard += time.Duration(len(pcm)) * time.Second / Rate
	}
	used, hours := cpuTime()-cpu, heard.Hours()
	t.Logf("%.2f h of speech: %d detector fires (%.2f/h), %d wakes (%.2f a day); %v working, %.3f%% of one core (process CPU %.3f%%); %d checks took %v",
		hours, fires, float64(fires)/hours, wakes, float64(wakes)/hours*24, spent.Round(time.Millisecond),
		100*spent.Seconds()/heard.Seconds(), 100*used.Seconds()/heard.Seconds(), fires, checks.Round(time.Millisecond))
	if wakes > 0 {
		t.Errorf("woke %d times in speech without the wake word", wakes)
	}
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
			lines, err := e.Hear(pcm[i:min(i+piece, len(pcm))], true, false)
			took := time.Since(start)
			if err != nil {
				t.Fatal(err)
			}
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

func abs(x float32) float32 { return float32(math.Abs(float64(x))) }
