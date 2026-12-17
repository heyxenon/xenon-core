package voice

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	ort "github.com/yalue/onnxruntime_go"

	"github.com/heyxenon/xenon-core/libxenon/internal/libs"
)

// Rate is the mic's samples a second.
const Rate = 16000

// Heard is what hearing made of the sound: the words of the person's line,
// none yet as it starts, Done once it is finished, with its Sound; or the
// sound of "Hey xenon" in Woke, which began Ago before the end of the sound
// heard.
type Heard struct {
	Words string
	Done  bool
	Sound []float32
	Woke  []float32
	Ago   time.Duration
}

// Ears is xenon's hearing: the wake word, and voice detection and speech to
// text while the person talks to xenon, and voiceprints. Sound is 16 kHz
// mono. Only Voice is safe for use by more than one goroutine.
type Ears struct {
	// CheckAt is the checker's score a wake needs, or 0 for the one in
	// thresholds.json.
	CheckAt float32

	vad       *vad
	stt       *stt
	wake      *wake
	speaker   *speaker
	speakerMu sync.Mutex // Voice runs beside Hear, as talk checks a turn on a timer

	held, partEvery, preRoll, detected int64 // Config's, in samples

	sound     []float32 // the last held samples
	at        int64     // samples heard since opening
	line      int64     // where the line being heard starts; -1 for none
	readLine  int64     // at, when the open line was last read
	listening bool      // voice detection heard the last sound
	vadFrom   int64     // where the sound voice detection hears since its reset begins
	heardTo   int64     // where the last line heard ends
	waking    bool      // the wake word heard the last sound
	wakeFrom  int64     // where the sound the wake word hears since starting over begins
	wokeAt    int64     // where listening starts after the last wake: the end of the step the detector fired on
}

var (
	libsMu   sync.Mutex
	libsOpen bool
)

// OpenEars opens hearing from the parts Get downloaded into dir, with ONNX
// Runtime and sherpa-onnx from libs, where the app ships them. A low-end
// device opens the parts c.Hearing(true) names.
func OpenEars(c Config, dir, libs string, lowEnd bool) (_ *Ears, err error) {
	if err = openLibs(libs); err != nil {
		return nil, err
	}
	e := &Ears{line: -1, held: samples(c.HeldSeconds), partEvery: samples(c.PartSeconds), preRoll: samples(c.PreRollSeconds), detected: samples(c.DetectedSeconds)}
	defer func() {
		if err != nil {
			e.Close()
		}
	}()
	parts := c.Hearing(lowEnd)
	path := func(file string) string {
		i := slices.IndexFunc(parts, func(p Part) bool { return p.Name == file })
		return parts[i].Path(dir)
	}
	if e.vad, err = openVAD(path("silero_vad_v5.onnx"), c.VAD); err != nil {
		return nil, err
	}
	if e.stt, err = openSTT(path("encoder_model.ort"), path("decoder_model_merged.ort"), path("tokens.txt"), c.SpeechToText); err != nil {
		return nil, err
	}
	if e.wake, err = openWake(filepath.Dir(path("thresholds.json")), c.Wake, lowEnd); err != nil {
		return nil, fmt.Errorf("the wake word didn't open: %w", err)
	}
	if e.speaker, err = openSpeaker(path("wespeaker_en_voxceleb_resnet34_LM.onnx"), c.Owner.Threads); err != nil {
		return nil, err
	}
	return e, nil
}

// openLibs loads ONNX Runtime and sherpa-onnx from dir, once per process.
func openLibs(dir string) error {
	libsMu.Lock()
	defer libsMu.Unlock()
	if libsOpen {
		return nil
	}
	ort.SetSharedLibraryPath(libs.Path(dir, "onnxruntime", "onnxruntime"))
	if err := ort.InitializeEnvironment(); err != nil {
		return fmt.Errorf("ONNX Runtime didn't load: %w", err)
	}
	if err := openSherpa(libs.Path(dir, "sherpa-onnx-c-api", "SherpaOnnxC")); err != nil {
		return err
	}
	libsOpen = true
	return nil
}

// Hear takes the next sound: while wake, the wake word hears it, and while
// listen, what the person says. Each starts over as it turns on. The wake
// word is never turned off around xenon's own voice, as starting over leaves
// it deaf for its warm-up, a second and a half.
func (e *Ears) Hear(pcm []float32, listen, wake bool) (heard []Heard, err error) {
	e.keep(pcm)
	if wake && !e.waking {
		e.wake.reset()
		e.wakeFrom = e.at - int64(len(pcm))
	}
	if listen && !e.listening {
		e.vad.reset()
		e.line, e.vadFrom, e.heardTo = -1, e.at-int64(len(pcm)), e.at-int64(len(pcm))
	}
	e.waking, e.listening = wake, listen
	if wake {
		if heard, err = e.woke(pcm); err != nil {
			return nil, err
		}
	}
	if listen {
		heard = append(heard, e.listen(pcm)...)
	}
	return heard, nil
}

// woke has the wake word hear pcm, and gives each "Hey xenon" in it.
func (e *Ears) woke(pcm []float32) (woke []Heard, err error) {
	fires, err := e.wake.hear(pcm)
	for _, f := range fires {
		if e.passes(f) {
			from, to := e.wakeFrom+int64(f.End-window)*frameStep-keep, e.wakeFrom+int64(f.End)*frameStep
			e.wokeAt = e.wakeFrom + int64(f.Step+1)*step
			woke = append(woke, Heard{Woke: slices.Clone(e.since(from, to)), Ago: time.Duration(e.at-from) * time.Second / Rate})
		}
	}
	return woke, err
}

// passes says whether the checker passed fire f, at CheckAt if it is set.
func (e *Ears) passes(f fire) bool {
	if e.CheckAt == 0 || len(f.Checked) == 0 {
		return f.Woke
	}
	return slices.Max(f.Checked) >= e.CheckAt
}

// AfterWake listens from the end of the last wake phrase, so the words said
// right after it, in the same breath, are the start of the person's ask.
func (e *Ears) AfterWake() []Heard {
	e.vad.reset()
	e.line, e.vadFrom, e.heardTo, e.listening = -1, e.wokeAt, e.wokeAt, true
	return e.listen(e.since(e.wokeAt, e.at))
}

// Since is the sound of the last ago, for a wake phrase and what came after it.
func (e *Ears) Since(ago time.Duration) []float32 {
	return slices.Clone(e.since(e.at-int64(ago)*Rate/int64(time.Second), e.at))
}

// listen has voice detection hear pcm, the last sound kept, and speech to
// text read each line it finishes, and every partSeconds the line still
// being said.
func (e *Ears) listen(pcm []float32) (heard []Heard) {
	if len(pcm) == 0 {
		return nil
	}
	for _, l := range e.vad.hear(pcm) {
		from, to := max(e.vadFrom+l[0]-e.preRoll, e.heardTo), e.vadFrom+l[1]
		sound := slices.Clone(e.since(from, to))
		heard = append(heard, Heard{Words: strings.TrimSpace(e.stt.words(sound)), Done: true, Sound: sound})
		e.line, e.heardTo = -1, to
	}
	speech := e.vad.speech()
	switch {
	case speech && e.line < 0:
		e.line, e.readLine = max(e.at-e.detected, e.heardTo), e.at
		heard = append(heard, Heard{})
	case !speech:
		e.line = -1
	}
	if e.line >= 0 && e.at-e.readLine >= e.partEvery {
		e.readLine = e.at
		heard = append(heard, Heard{Words: strings.TrimSpace(e.stt.words(e.since(e.line, e.at)))})
	}
	return heard
}

// Voice is the voiceprint of a voice in pcm, to tell the owner from other
// people. It is safe beside Hear.
func (e *Ears) Voice(pcm []float32) []float32 {
	e.speakerMu.Lock()
	defer e.speakerMu.Unlock()
	if len(pcm) == 0 || e.speaker == nil {
		return nil
	}
	return e.speaker.voice(pcm)
}

// Reset forgets the line being heard, as after the mic was closed.
func (e *Ears) Reset() {
	e.listening = false
}

// ResetWake starts the wake word over, as after the mic opened again.
func (e *Ears) ResetWake() {
	e.waking = false
}

func (e *Ears) keep(pcm []float32) {
	e.sound = append(e.sound, pcm...)
	if over := len(e.sound) - int(e.held); over > 0 {
		e.sound = e.sound[over:]
	}
	e.at += int64(len(pcm))
}

// since is the sound kept from sample from to sample to.
func (e *Ears) since(from, to int64) []float32 {
	start := e.at - int64(len(e.sound))
	from, to = max(from, start), min(to, e.at)
	if from >= to {
		return nil
	}
	return e.sound[from-start : to-start]
}

// Close frees hearing.
func (e *Ears) Close() {
	if e.wake != nil {
		e.wake.close()
	}
	if e.vad != nil {
		e.vad.close()
	}
	if e.stt != nil {
		e.stt.close()
	}
	e.speakerMu.Lock()
	defer e.speakerMu.Unlock()
	if e.speaker != nil {
		e.speaker.close()
		e.speaker = nil
	}
}
