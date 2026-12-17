package voice

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"

	ort "github.com/yalue/onnxruntime_go"
)

// The wake models' shapes: the front end turns each step of sound into two
// frames of bands, and the checker looks at a window of frames.
const (
	step       = Rate / 50 // samples per detector score: 20 ms
	frameStep  = step / 2  // samples per frame
	keep       = 352       // samples the front end keeps from the step before
	bands      = 40
	window     = 198 // frames the checker looks at: about 2 s
	keptFrames = 400 // frames kept for the checker: its window and its latest offset
)

// thresholds is the wake models' thresholds.json: each stage's model and
// the score it wakes at, and the cheaper ones for a low-end device.
type thresholds struct {
	Stage1 struct {
		Model       string
		Thr         float32
		RefractoryS float64 `json:"refractory_s"`
		WarmupS     float64 `json:"warmup_s"`
	}
	Stage2 struct {
		Model   string
		Thr     float32
		Offsets []int `json:"offsets_frames"`
	}
	LowEnd json.RawMessage `json:"low_end"`
}

// wake hears "Hey xenon" in two stages: a small detector scores every step,
// and when it fires, a checker looks at the last 2 s around it.
type wake struct {
	thr                          thresholds
	front, detector, checker     *ort.AdvancedSession
	audio, aBuf, newABuf, frames *ort.Tensor[float32]
	states, newStates            []*ort.Tensor[float32] // the detector's, carried from step to step
	logit, checked, mel          *ort.Tensor[float32]

	held    []float32 // sound not yet a whole step
	steps   int       // steps scored since starting over
	quiet   int       // the step before which the detector may not fire again
	fired   int       // the step of a fire waiting for the checker; -1 for none
	firedAt float32   // the detector's score at that step
	bands   [][bands]float32
	first   int // the frame bands[0] is
}

// fire is a step the detector fired on, and what the checker made of it.
type fire struct {
	Step    int
	Logit   float32
	Checked []float32 // the checker's score of each window
	Woke    bool
	End     int // the frame the best window ends at
}

// openWake opens the wake models in dir, with the low-end detector and its
// thresholds on a low-end device.
func openWake(dir string, c WakeConfig, lowEnd bool) (_ *wake, err error) {
	w := &wake{fired: -1}
	defer func() {
		if err != nil {
			w.close()
		}
	}()
	body, err := os.ReadFile(filepath.Join(dir, "thresholds.json"))
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(body, &w.thr); err == nil && lowEnd && w.thr.LowEnd != nil {
		err = json.Unmarshal(w.thr.LowEnd, &w.thr)
	}
	if err != nil {
		return nil, err
	}
	opts, err := ort.NewSessionOptions()
	if err != nil {
		return nil, err
	}
	defer func() { _ = opts.Destroy() }()
	_ = opts.SetIntraOpNumThreads(c.Threads)
	_ = opts.SetInterOpNumThreads(c.Threads)
	_ = opts.AddSessionConfigEntry("session.intra_op.allow_spinning", "0") // it runs every 20 ms: waiting threads sleep
	tensor := func(dims ...int64) *ort.Tensor[float32] {
		t, e := ort.NewEmptyTensor[float32](ort.NewShape(dims...))
		if err == nil {
			err = e
		}
		return t
	}
	w.audio, w.aBuf, w.newABuf, w.frames = tensor(1, step), tensor(1, keep), tensor(1, keep), tensor(1, 2, bands)
	w.logit, w.checked, w.mel = tensor(1), tensor(1), tensor(1, window, bands)
	if err != nil {
		return nil, err
	}
	if w.front, err = ort.NewAdvancedSession(filepath.Join(dir, "frontend.onnx"), []string{"audio", "a_buf"}, []string{"frames", "new_a_buf"},
		[]ort.Value{w.audio, w.aBuf}, []ort.Value{w.frames, w.newABuf}, opts); err != nil {
		return nil, err
	}
	detector := filepath.Join(dir, w.thr.Stage1.Model)
	in, _, err := ort.GetInputOutputInfo(detector)
	if err != nil {
		return nil, err
	}
	names, newNames, ins, outs := []string{"frames"}, []string{"logit"}, []ort.Value{w.frames}, []ort.Value{w.logit}
	for _, i := range in[1:] { // its state, each given back as new_<name>
		s, n := tensor(i.Dimensions...), tensor(i.Dimensions...)
		w.states, w.newStates = append(w.states, s), append(w.newStates, n)
		names, newNames, ins, outs = append(names, i.Name), append(newNames, "new_"+i.Name), append(ins, s), append(outs, n)
	}
	if err != nil {
		return nil, err
	}
	if w.detector, err = ort.NewAdvancedSession(detector, names, newNames, ins, outs, opts); err != nil {
		return nil, err
	}
	if w.checker, err = ort.NewAdvancedSession(filepath.Join(dir, w.thr.Stage2.Model), []string{"mel"}, []string{"logit"},
		[]ort.Value{w.mel}, []ort.Value{w.checked}, opts); err != nil {
		return nil, err
	}
	return w, nil
}

// hear takes sound and gives what the detector fired on, each once the
// checker has looked at it. The detector fires at most once a refractory
// period, and not in its warm-up after starting over.
func (w *wake) hear(pcm []float32) (fires []fire, err error) {
	w.held = append(w.held, pcm...)
	for len(w.held) >= step {
		copy(w.audio.GetData(), w.held[:step])
		w.held = w.held[step:]
		if err := w.front.Run(); err != nil {
			return fires, err
		}
		copy(w.aBuf.GetData(), w.newABuf.GetData())
		f := w.frames.GetData()
		w.bands = append(w.bands, [bands]float32(f[:bands]), [bands]float32(f[bands:]))
		if over := len(w.bands) - keptFrames; over > 0 {
			w.bands, w.first = w.bands[over:], w.first+over
		}
		if err := w.detector.Run(); err != nil {
			return fires, err
		}
		for i, s := range w.newStates {
			copy(w.states[i].GetData(), s.GetData())
		}
		s, seconds := w.steps, float64(step)/Rate
		w.steps++
		if logit := w.logit.GetData()[0]; logit >= w.thr.Stage1.Thr && s >= w.quiet && float64(s)*seconds >= w.thr.Stage1.WarmupS && w.fired < 0 {
			w.fired, w.firedAt, w.quiet = s, logit, s+int(math.Ceil(w.thr.Stage1.RefractoryS/seconds-1e-9))
		}
		if w.fired >= 0 && w.first+len(w.bands) >= frameAfter(w.fired)+w.thr.Stage2.Offsets[len(w.thr.Stage2.Offsets)-1] {
			f, err := w.check()
			if err != nil {
				return fires, err
			}
			fires = append(fires, f)
		}
	}
	return fires, nil
}

// frameAfter is the first frame after step s.
func frameAfter(s int) int { return 2*s + 2 }

// check has the checker look at each window around the fire waiting, each
// ending an offset from it; it wakes if the best scores at least its
// threshold.
func (w *wake) check() (fire, error) {
	f := fire{Step: w.fired, Logit: w.firedAt, End: -1}
	at := frameAfter(w.fired)
	w.fired = -1
	best := float32(math.Inf(-1))
	for _, k := range w.thr.Stage2.Offsets {
		end := at + k - w.first
		if end < window || end > len(w.bands) {
			continue
		}
		mel := w.mel.GetData()
		for i, b := range w.bands[end-window : end] {
			copy(mel[i*bands:], b[:])
		}
		if err := w.checker.Run(); err != nil {
			return f, err
		}
		score := w.checked.GetData()[0]
		f.Checked = append(f.Checked, score)
		if score > best {
			best, f.End = score, at+k
		}
	}
	f.Woke = best >= w.thr.Stage2.Thr
	return f, nil
}

// reset starts over, as after the mic was closed.
func (w *wake) reset() {
	for _, t := range append([]*ort.Tensor[float32]{w.aBuf}, w.states...) {
		clear(t.GetData())
	}
	w.held, w.bands, w.first, w.steps, w.quiet, w.fired = nil, nil, 0, 0, 0, -1
}

func (w *wake) close() {
	for _, s := range []*ort.AdvancedSession{w.front, w.detector, w.checker} {
		if s != nil {
			_ = s.Destroy()
		}
	}
	for _, t := range append([]*ort.Tensor[float32]{w.audio, w.aBuf, w.newABuf, w.frames, w.logit, w.checked, w.mel}, append(w.states, w.newStates...)...) {
		if t != nil {
			_ = t.Destroy()
		}
	}
}
