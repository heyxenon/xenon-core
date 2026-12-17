package voice

/*
#cgo CFLAGS: -I${SRCDIR}/../third_party/sherpa-onnx
#cgo linux LDFLAGS: -ldl
#include <stdlib.h>
#include <string.h>
#include "c-api.h"
#ifdef _WIN32
#include <windows.h>
static void *openLib(const char *path) { return (void *)LoadLibraryA(path); }
static void *symbol(void *lib, const char *name) { return (void *)GetProcAddress((HMODULE)lib, name); }
#else
#include <dlfcn.h>
static void *openLib(const char *path) { return dlopen(path, RTLD_NOW | RTLD_GLOBAL); }
static void *symbol(void *lib, const char *name) { return dlsym(lib, name); }
#endif

#define SHERPA(X) \
	X(SherpaOnnxCreateVoiceActivityDetector) X(SherpaOnnxDestroyVoiceActivityDetector) \
	X(SherpaOnnxVoiceActivityDetectorAcceptWaveform) X(SherpaOnnxVoiceActivityDetectorEmpty) \
	X(SherpaOnnxVoiceActivityDetectorDetected) X(SherpaOnnxVoiceActivityDetectorFront) \
	X(SherpaOnnxVoiceActivityDetectorPop) X(SherpaOnnxDestroySpeechSegment) X(SherpaOnnxVoiceActivityDetectorReset) \
	X(SherpaOnnxCreateOfflineRecognizer) X(SherpaOnnxDestroyOfflineRecognizer) \
	X(SherpaOnnxCreateOfflineStream) X(SherpaOnnxDestroyOfflineStream) X(SherpaOnnxAcceptWaveformOffline) \
	X(SherpaOnnxDecodeOfflineStream) X(SherpaOnnxGetOfflineStreamResult) X(SherpaOnnxDestroyOfflineRecognizerResult) \
	X(SherpaOnnxCreateSpeakerEmbeddingExtractor) X(SherpaOnnxDestroySpeakerEmbeddingExtractor) \
	X(SherpaOnnxSpeakerEmbeddingExtractorDim) X(SherpaOnnxSpeakerEmbeddingExtractorCreateStream) \
	X(SherpaOnnxOnlineStreamAcceptWaveform) X(SherpaOnnxOnlineStreamInputFinished) \
	X(SherpaOnnxSpeakerEmbeddingExtractorIsReady) X(SherpaOnnxSpeakerEmbeddingExtractorComputeEmbedding) \
	X(SherpaOnnxSpeakerEmbeddingExtractorDestroyEmbedding) X(SherpaOnnxDestroyOnlineStream)

#define POINTER(f) static __typeof__(&f) p_##f;
SHERPA(POINTER)
#define FIND(f) if (!(p_##f = (__typeof__(&f))symbol(lib, #f))) return #f;

static const char *openSherpa(const char *path) {
	void *lib = openLib(path);
	if (!lib) return "the library";
	SHERPA(FIND)
	return NULL;
}

typedef const SherpaOnnxVoiceActivityDetector *VAD;
typedef const SherpaOnnxOfflineRecognizer *Recognizer;
typedef const SherpaOnnxOfflineStream *Line;
typedef const SherpaOnnxSpeakerEmbeddingExtractor *Speaker;
typedef const SherpaOnnxOnlineStream *Take;

static VAD vadOpen(const SherpaOnnxVadModelConfig *c, float buffer) { return p_SherpaOnnxCreateVoiceActivityDetector(c, buffer); }
static void vadClose(VAD v) { p_SherpaOnnxDestroyVoiceActivityDetector(v); }
static void vadHear(VAD v, const float *s, int n) { p_SherpaOnnxVoiceActivityDetectorAcceptWaveform(v, s, n); }
static int vadDone(VAD v) { return !p_SherpaOnnxVoiceActivityDetectorEmpty(v); }
static int vadSpeech(VAD v) { return p_SherpaOnnxVoiceActivityDetectorDetected(v); }
static const SherpaOnnxSpeechSegment *vadLine(VAD v) { return p_SherpaOnnxVoiceActivityDetectorFront(v); }
static void vadNext(VAD v, const SherpaOnnxSpeechSegment *s) { p_SherpaOnnxDestroySpeechSegment(s); p_SherpaOnnxVoiceActivityDetectorPop(v); }
static void vadReset(VAD v) { p_SherpaOnnxVoiceActivityDetectorReset(v); }

static Recognizer sttOpen(const SherpaOnnxOfflineRecognizerConfig *c) { return p_SherpaOnnxCreateOfflineRecognizer(c); }
static void sttClose(Recognizer r) { p_SherpaOnnxDestroyOfflineRecognizer(r); }
static char *sttWords(Recognizer r, const float *s, int n) {
	Line l = p_SherpaOnnxCreateOfflineStream(r);
	p_SherpaOnnxAcceptWaveformOffline(l, 16000, s, n);
	p_SherpaOnnxDecodeOfflineStream(r, l);
	const SherpaOnnxOfflineRecognizerResult *res = p_SherpaOnnxGetOfflineStreamResult(l);
	char *words = res && res->text ? strdup(res->text) : NULL;
	if (res) p_SherpaOnnxDestroyOfflineRecognizerResult(res);
	p_SherpaOnnxDestroyOfflineStream(l);
	return words;
}

static Speaker speakerOpen(const SherpaOnnxSpeakerEmbeddingExtractorConfig *c) { return p_SherpaOnnxCreateSpeakerEmbeddingExtractor(c); }
static void speakerClose(Speaker sp) { p_SherpaOnnxDestroySpeakerEmbeddingExtractor(sp); }
static int speakerDim(Speaker sp) { return p_SherpaOnnxSpeakerEmbeddingExtractorDim(sp); }
static int speakerVoice(Speaker sp, const float *s, int n, float *out) {
	Take t = p_SherpaOnnxSpeakerEmbeddingExtractorCreateStream(sp);
	p_SherpaOnnxOnlineStreamAcceptWaveform(t, 16000, s, n);
	p_SherpaOnnxOnlineStreamInputFinished(t);
	int dim = 0;
	if (p_SherpaOnnxSpeakerEmbeddingExtractorIsReady(sp, t)) {
		const float *v = p_SherpaOnnxSpeakerEmbeddingExtractorComputeEmbedding(sp, t);
		dim = p_SherpaOnnxSpeakerEmbeddingExtractorDim(sp);
		memcpy(out, v, dim * sizeof(float));
		p_SherpaOnnxSpeakerEmbeddingExtractorDestroyEmbedding(v);
	}
	p_SherpaOnnxDestroyOnlineStream(t);
	return dim;
}
*/
import "C"

import (
	"bytes"
	"compress/zlib"
	"errors"
	"unsafe"
)

// openSherpa loads sherpa-onnx's C library; ONNX Runtime must be loaded
// first, from the same folder.
func openSherpa(path string) error {
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	if missing := C.openSherpa(p); missing != nil {
		return errors.New("sherpa-onnx didn't load: " + C.GoString(missing) + " is missing in " + path)
	}
	return nil
}

// cStrings keeps C copies of Go strings until free.
type cStrings []*C.char

func (s *cStrings) of(v string) *C.char {
	c := C.CString(v)
	*s = append(*s, c)
	return c
}

func (s cStrings) free() {
	for _, c := range s {
		C.free(unsafe.Pointer(c))
	}
}

type vad struct {
	p      C.VAD
	window int
}

func openVAD(model string, vc VADConfig) (*vad, error) {
	var s cStrings
	defer s.free()
	var c C.SherpaOnnxVadModelConfig
	c.silero_vad.model = s.of(model)
	c.silero_vad.threshold = C.float(vc.Threshold)
	c.silero_vad.min_silence_duration = C.float(vc.MinSilenceSeconds)
	c.silero_vad.min_speech_duration = C.float(vc.MinSpeechSeconds)
	c.silero_vad.window_size = C.int32_t(vc.Window)
	c.silero_vad.max_speech_duration = C.float(vc.MaxSpeechSeconds)
	c.sample_rate, c.num_threads, c.provider = Rate, C.int32_t(vc.Threads), s.of("cpu")
	if v := C.vadOpen(&c, C.float(vc.BufferSeconds)); v != nil {
		return &vad{v, vc.Window}, nil
	}
	return nil, errors.New("voice detection didn't open " + model)
}

// hear takes sound and gives the lines finished in it: where each starts
// and ends, in samples since the last reset. It is fed a window at a time,
// as sherpa-onnx dates a line's start from the end of the sound it was
// given last.
func (v *vad) hear(pcm []float32) (lines [][2]int64) {
	for at := 0; at < len(pcm); at += v.window {
		piece := pcm[at:min(at+v.window, len(pcm))]
		C.vadHear(v.p, (*C.float)(&piece[0]), C.int(len(piece)))
		for C.vadDone(v.p) != 0 {
			seg := C.vadLine(v.p)
			lines = append(lines, [2]int64{int64(seg.start), int64(seg.start) + int64(seg.n)})
			C.vadNext(v.p, seg)
		}
	}
	return lines
}

func (v *vad) speech() bool { return C.vadSpeech(v.p) != 0 }
func (v *vad) reset()       { C.vadReset(v.p) }
func (v *vad) close()       { C.vadClose(v.p) }

type stt struct {
	p     C.Recognizer
	quiet float32 // STTConfig's QuietPeak
	pad   int     // PadSeconds, in samples
	loop  float64 // and LoopRatio
}

func openSTT(encoder, decoder, tokens string, sc STTConfig) (*stt, error) {
	var s cStrings
	defer s.free()
	var c C.SherpaOnnxOfflineRecognizerConfig
	c.feat_config.sample_rate, c.feat_config.feature_dim = 16000, 80
	c.model_config.moonshine.encoder = s.of(encoder)
	c.model_config.moonshine.merged_decoder = s.of(decoder)
	c.model_config.tokens = s.of(tokens)
	c.model_config.num_threads, c.model_config.provider = C.int32_t(sc.Threads), s.of("cpu")
	c.decoding_method = s.of("greedy_search")
	if r := C.sttOpen(&c); r != nil {
		return &stt{r, sc.QuietPeak, int(samples(sc.PadSeconds)), sc.LoopRatio}, nil
	}
	return nil, errors.New("speech to text didn't open " + encoder)
}

// words is what was said in pcm; none if speech to text looped on it.
func (r *stt) words(pcm []float32) string {
	if len(pcm) == 0 {
		return ""
	}
	pcm = r.forSpeech(pcm)
	w := C.sttWords(r.p, (*C.float)(&pcm[0]), C.int(len(pcm)))
	defer C.free(unsafe.Pointer(w))
	if words := C.GoString(w); !looped(words, r.loop) {
		return words
	}
	return ""
}

// looped says whether words are speech to text looping, as Moonshine does
// on noise ("the website of the website of …"): text that compresses more
// than ratio, Whisper's test. sherpa-onnx caps the words only at 15 tokens a
// second of sound, which leaves room for dozens of loops.
func looped(words string, ratio float64) bool {
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	_, _ = w.Write([]byte(words))
	w.Close()
	return float64(len(words)) > ratio*float64(z.Len())
}

func (r *stt) close() { C.sttClose(r.p) }

// forSpeech is pcm as Moonshine hears it best: quiet speech brought up to
// a normal level, then a moment of quiet.
func (r *stt) forSpeech(pcm []float32) []float32 {
	var peak float32
	for _, s := range pcm {
		peak = max(peak, s, -s)
	}
	gain := float32(1)
	if peak > 0 && peak < r.quiet {
		gain = r.quiet / peak
	}
	out := make([]float32, len(pcm)+r.pad)
	for i, s := range pcm {
		out[i] = s * gain
	}
	return out
}

// speaker makes voiceprints: WeSpeaker's summary of how a voice sounds.
type speaker struct {
	p   C.Speaker
	dim int
}

func openSpeaker(model string, threads int) (*speaker, error) {
	var s cStrings
	defer s.free()
	var c C.SherpaOnnxSpeakerEmbeddingExtractorConfig
	c.model, c.num_threads, c.provider = s.of(model), C.int32_t(threads), s.of("cpu")
	if sp := C.speakerOpen(&c); sp != nil {
		return &speaker{sp, int(C.speakerDim(sp))}, nil
	}
	return nil, errors.New("voiceprints didn't open " + model)
}

// voice is pcm's voiceprint, or none for sound too short to have one.
func (sp *speaker) voice(pcm []float32) []float32 {
	out := make([]float32, sp.dim)
	n := C.speakerVoice(sp.p, (*C.float)(&pcm[0]), C.int(len(pcm)), (*C.float)(&out[0]))
	return out[:n]
}

func (sp *speaker) close() { C.speakerClose(sp.p) }
