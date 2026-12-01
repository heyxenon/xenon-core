package voice

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	ort "github.com/yalue/onnxruntime_go"

	"github.com/heyxenon/xenon/libxenon/internal/libs"
)

// Rate is the mic's samples a second.
const Rate = 16000

// Heard is what hearing made of the sound: the words of the person's line,
// none yet as it starts, Done once it is finished.
type Heard struct {
	Words string
	Done  bool
}

// Ears is xenon's hearing: voice detection and speech to text while the
// person talks to xenon. Sound is 16 kHz mono. It is not safe for use by
// more than one goroutine.
type Ears struct {
	vad *vad
	stt *stt

	held, partEvery, preRoll, detected int64 // Config's, in samples

	sound     []float32 // the last held samples
	at        int64     // samples heard since opening
	line      int64     // where the line being heard starts; -1 for none
	readLine  int64     // at, when the open line was last read
	listening bool      // voice detection heard the last sound
	vadFrom   int64     // where the sound voice detection hears since its reset begins
	heardTo   int64     // where the last line heard ends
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

// Hear takes the next sound and gives what was heard of the person in it:
// voice detection hears it, and speech to text reads each line it finishes,
// and every partSeconds the line still being said.
func (e *Ears) Hear(pcm []float32) (heard []Heard) {
	e.keep(pcm)
	if !e.listening {
		e.vad.reset()
		e.line, e.vadFrom, e.heardTo = -1, e.at-int64(len(pcm)), e.at-int64(len(pcm))
		e.listening = true
	}
	if len(pcm) == 0 {
		return nil
	}
	for _, l := range e.vad.hear(pcm) {
		from, to := max(e.vadFrom+l[0]-e.preRoll, e.heardTo), e.vadFrom+l[1]
		heard = append(heard, Heard{Words: strings.TrimSpace(e.stt.words(e.since(from, to))), Done: true})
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

// Reset forgets the line being heard, as after the mic was closed.
func (e *Ears) Reset() {
	e.listening = false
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
	if e.vad != nil {
		e.vad.close()
	}
	if e.stt != nil {
		e.stt.close()
	}
}
