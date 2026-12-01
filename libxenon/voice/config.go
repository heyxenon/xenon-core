package voice

import "time"

// Config is xenon.jsonc's "voice": the models hearing downloads, how it
// hears, and how soon a reply is spoken (README.md#settings).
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

	EarlyClauseLetters int `json:"earlyClauseLetters"`
	EarlyWords         int `json:"earlyWords"`

	VAD          VADConfig `json:"vad"`
	SpeechToText STTConfig `json:"speechToText"`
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
