package thinking

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"sync"

	"charm.land/catwalk/v3/pkg/catwalk"
	"github.com/ardanlabs/kronk/sdk/kronk"
	"github.com/ardanlabs/kronk/sdk/kronk/model"
	"github.com/ardanlabs/kronk/sdk/tools/libs"
	"github.com/ardanlabs/kronk/sdk/tools/models"
	"github.com/hybridgroup/yzma/pkg/llama"
	"google.golang.org/adk/v2/model/openaimodel"
	"google.golang.org/genai"
)

// Local is the provider for models that run on this device. Model.Name is a
// GGUF source on Hugging Face, e.g. "unsloth/Qwen3-0.6B-Q8_0".
const Local = "local"

var localModels = []catwalk.Provider{{
	ID:   Local,
	Name: "On this device",
	Models: []catwalk.Model{
		{ID: "unsloth/Qwen3.5-4B-GGUF:Q4_0", Name: "Qwen3.5 4B"},
	},
}}

var (
	libsMu    sync.Mutex
	libsReady bool
)

// LocalSource is where a local model comes from: Model is a GGUF source on
// Hugging Face, downloaded into Dir. llama.cpp is loaded from Libs, or
// downloaded for this machine if Libs is empty.
type LocalSource struct{ Dir, Libs, Model string }

// LocalModel is a GGUF model running on this device. It answers OpenAI Chat
// Completions, so this device and the others on the network can use it.
type LocalModel struct {
	Window int // context window in tokens
	krn    *kronk.Kronk
}

// Served is a local model as the network serves it: at URL, through Client.
type Served struct {
	Model  *LocalModel
	URL    string
	Client *http.Client
}

// LoadLocal loads a GGUF model with Kronk, downloading what it needs first.
// Cancelling ctx stops a download.
func LoadLocal(ctx context.Context, s LocalSource) (*LocalModel, error) {
	base := filepath.Join(s.Dir, "localmodels")
	if err := loadLibs(ctx, base, s.Libs); err != nil {
		return nil, err
	}
	store, err := models.NewWithPaths(base)
	if err != nil {
		return nil, err
	}
	files, err := store.Download(ctx, kronk.DiscardLogger, s.Model)
	if err != nil {
		return nil, err
	}
	krn, err := newKronk(files.ModelFiles)
	if err != nil {
		return nil, err
	}
	return &LocalModel{Window: krn.ModelConfig().ContextWindow(), krn: krn}, nil
}

// newKronk runs on the Snapdragon NPU alone when there is one: Kronk's
// auto-tune takes it for a CPU. Chips llama.cpp's NPU code can't open fall
// back to the CPU.
func newKronk(files []string) (*kronk.Kronk, error) {
	const npu = "HTP0"
	if llama.GGMLBackendDeviceByName(npu) == 0 {
		return kronk.New(model.WithModelFiles(files), model.WithAutoTune(true))
	}
	if krn, err := kronk.New(model.WithModelFiles(files), model.WithDevices([]string{npu})); err == nil {
		return krn, nil
	}
	return kronk.New(model.WithModelFiles(files), model.WithDevices([]string{"CPU"}), model.WithAutoTune(true))
}

// ServeHTTP answers an OpenAI Chat Completions request.
func (m *LocalModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req model.D
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	req["enable_thinking"] = false // on a CPU, thinking can use up the whole reply
	if _, err := m.krn.ChatStreamingHTTP(r.Context(), w, model.MapToModelD(req)); err != nil && !errors.Is(err, kronk.ErrResponseCommitted) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// Close unloads the model.
func (m *LocalModel) Close() {
	m.krn.Unload(context.Background())
}

// NewLocal returns an Agent for the local model c.Model, served as s.
func NewLocal(c Config, s Served) (*Agent, error) {
	llm, err := openaimodel.NewModel(context.Background(), c.Model.Name, &openaimodel.ClientConfig{
		// Any key: an empty one makes ADK send OPENAI_API_KEY from the environment.
		APIKey: "local", BaseURL: s.URL, HTTPClient: s.Client, API: openaimodel.APIChatCompletions,
	})
	if err != nil {
		return nil, err
	}
	// Small models can repeat themselves until the window fills; cap the reply.
	gen := &genai.GenerateContentConfig{MaxOutputTokens: int32(min(1024, s.Model.Window/4))}
	return newAgent(c, llm, gen, s.Model.Window, personaSmall)
}

// loadLibs loads llama.cpp from dir. Phone apps ship it; on desktops dir is
// empty and the build for this machine's hardware is downloaded into base.
// It runs once per process, but a failed download is retried next time.
func loadLibs(ctx context.Context, base, dir string) error {
	libsMu.Lock()
	defer libsMu.Unlock()
	if libsReady {
		return nil
	}
	downloadLibs := dir == ""
	if downloadLibs {
		l, err := libs.New(libs.WithBasePath(base), libs.WithDetect(ctx, kronk.DiscardLogger), libs.WithValidation(true))
		if err != nil {
			return err
		}
		if _, err := l.Download(ctx, kronk.DiscardLogger); err != nil {
			return err
		}
		dir = l.LibsPath()
	}
	if err := kronk.Init(kronk.WithLibPath(dir)); err != nil {
		return err
	}
	libsReady = true
	return nil
}
