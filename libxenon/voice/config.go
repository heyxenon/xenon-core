package voice

import "time"

// Config is xenon.jsonc's "voice": the models hearing downloads, how it
// hears, the wake word, the owner's voice, how soon a reply is spoken, the
// natural voice, how the person cuts in, and drafts of the reply
// (README.md#settings).
type Config struct {
	LowEndGB          int     `json:"lowEndGB"`
	MicQueue          int     `json:"micQueue"`
	WhileReadySeconds float64 `json:"whileReadySeconds"`
	HeldSeconds       float64 `json:"heldSeconds"`
	PartSeconds       float64 `json:"partSeconds"`
	PreRollSeconds    float64 `json:"preRollSeconds"`
	DetectedSeconds   float64 `json:"detectedSeconds"`
	TurnOverSeconds   float64 `json:"turnOverSeconds"`
	LineOpenSeconds   float64 `json:"lineOpenSeconds"`
	BehindSeconds     float64 `json:"behindSeconds"`
	FilePieceSeconds  float64 `json:"filePieceSeconds"`
	FileQuietSeconds  float64 `json:"fileQuietSeconds"`
	FollowUpSeconds   float64 `json:"followUpSeconds"`

	EarlyClauseLetters int `json:"earlyClauseLetters"`
	EarlyWords         int `json:"earlyWords"`

	CutInWords      int     `json:"cutInWords"`
	OwnWordsPercent int     `json:"ownWordsPercent"`
	OwnWordsSeconds float64 `json:"ownWordsSeconds"`
	EchoTailSeconds float64 `json:"echoTailSeconds"`

	DraftStartTokens  int     `json:"draftStartTokens"`
	DraftSliceSeconds float64 `json:"draftSliceSeconds"`

	TalkTo TalkToConfig `json:"talkTo"`

	VAD          VADConfig          `json:"vad"`
	SpeechToText STTConfig          `json:"speechToText"`
	Wake         WakeConfig         `json:"wake"`
	Owner        OwnerConfig        `json:"owner"`
	NaturalVoice NaturalVoiceConfig `json:"naturalVoice"`
}

// TalkToConfig is talking to another device: how the sound crosses to it
// and how each end tells the other is gone.
type TalkToConfig struct {
	FrameSeconds  float64 `json:"frameSeconds"`
	BeatSeconds   float64 `json:"beatSeconds"`
	SilentSeconds float64 `json:"silentSeconds"`
	PlayedSeconds float64 `json:"playedSeconds"`
}

// VADConfig is voice detection: Silero VAD.
type VADConfig struct {
	Model             Model   `json:"model"`
	Threads           int     `json:"threads"`
	Threshold         float64 `json:"threshold"`
	MinSilenceSeconds float64 `json:"minSilenceSeconds"`
	MinSpeechSeconds  float64 `json:"minSpeechSeconds"`
	MaxSpeechSeconds  float64 `json:"maxSpeechSeconds"`
	Window            int     `json:"window"`
	BufferSeconds     float64 `json:"bufferSeconds"`
}

// STTConfig is speech to text: Moonshine, and the smaller one for a low-end
// device.
type STTConfig struct {
	Model       Model   `json:"model"`
	LowEndModel Model   `json:"lowEndModel"`
	Threads     int     `json:"threads"`
	QuietPeak   float32 `json:"quietPeak"`
	PadSeconds  float64 `json:"padSeconds"`
	LoopRatio   float64 `json:"loopRatio"`
}

// WakeConfig is the wake word, xenon-wake: thresholds.json, the front end
// and the checker, and the detector, the cheaper one on a low-end device.
type WakeConfig struct {
	Threads        int   `json:"threads"`
	Model          Model `json:"model"`
	Detector       File  `json:"detector"`
	LowEndDetector File  `json:"lowEndDetector"`
}

// OwnerConfig is the owner's voice: how teaching hears it, the wake and ask
// checks' thresholds, the wake checker's score with the check on, and the
// voiceprint model, WeSpeaker.
type OwnerConfig struct {
	Phrases        int     `json:"phrases"`
	Sentences      int     `json:"sentences"`
	ReadOutSeconds float64 `json:"readOutSeconds"`
	WakeAt         float32 `json:"wakeAt"`
	AskAt          float32 `json:"askAt"`
	CheckerScore   float32 `json:"checkerScore"`
	Threads        int     `json:"threads"`
	Model          Model   `json:"model"`
}

// NaturalVoiceConfig is the natural voice, Pocket TTS: its files, the
// backbone first and then the mmproj that holds its voices, and the one
// voice it speaks in.
type NaturalVoiceConfig struct {
	Model Model  `json:"model"`
	Voice string `json:"voice"`
}

// Model is a model voice downloads: files of a Hugging Face repo at a
// commit.
type Model struct {
	Repo   string `json:"repo"`
	Commit string `json:"commit"`
	Files  []File `json:"files"`
}

// File is a file of a Model, with its size and SHA-256.
type File struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// samples is seconds of the mic's sound.
func samples(seconds float64) int64 { return int64(seconds * Rate) }

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }
