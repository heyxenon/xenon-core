// Local models run through Kronk, whose FFI library is loaded as the program
// starts and exists only on 64-bit systems; iOS can't load it at all.
//
//go:build (linux || windows || darwin) && (amd64 || arm64) && !ios && !nolocal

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

// The models offered, from a small phone up to a computer with a graphics
// card.
var localModels = []catwalk.Provider{{
	ID:   Local,
	Name: "On this device",
	Models: []catwalk.Model{
		{ID: "unsloth/Qwen3.5-0.8B-GGUF:Q4_0", Name: "Qwen3.5 0.8B"},
		{ID: "Qwen/Qwen3-VL-2B-Instruct-GGUF:Q4_K_M", Name: "Qwen3-VL 2B"},
		{ID: "unsloth/Qwen3.5-4B-GGUF:Q4_0", Name: "Qwen3.5 4B"},
		{ID: "Qwen/Qwen3-VL-8B-Instruct-GGUF:Q4_K_M", Name: "Qwen3-VL 8B"},
		{ID: "prithivMLmods/inclusionAI-UI-Venus-2-9B-GGUF:Q4_0", Name: "UI-Venus 9B"},
	},
}}

var (
	libsMu    sync.Mutex
	libsReady bool
)

// LocalModel is a GGUF model running on this device, for this device's own
// agent: other devices think on the device, never on its model.
type LocalModel struct {
	Window int // context window in tokens
	krn    *kronk.Kronk
}

// LoadLocal loads a GGUF model with Kronk, downloading what it needs first.
// Cancelling ctx stops a download.
func LoadLocal(ctx context.Context, s LocalSource) (*LocalModel, error) {
	base := filepath.Join(s.Dir, "localmodels")
	if err := loadLibs(ctx, base, s.Libs); err != nil {
		return nil, err
	}
	files, vision, err := localFiles(ctx, base, s)
	if err != nil {
		return nil, err
	}
	krn, err := newKronk(files, vision)
	if err != nil {
		return nil, err
	}
	return &LocalModel{Window: krn.ModelConfig().ContextWindow(), krn: krn}, nil
}

// localFiles finds the files of s.Model, and its vision file or "": a model
// added from a file is here already, one on Hugging Face is downloaded.
func localFiles(ctx context.Context, base string, s LocalSource) ([]string, string, error) {
	if model, vision, ok := addedFiles(s.Dir, s.Model); ok {
		return []string{model}, vision, nil
	}
	store, err := models.NewWithPaths(base)
	if err != nil {
		return nil, "", err
	}
	files, err := store.Download(ctx, kronk.DiscardLogger, s.Model)
	if err != nil {
		return nil, "", err
	}
	return files.ModelFiles, "", keepDownloaded(s.Dir, s.Model, files.ModelFiles)
}

// newKronk runs on the Snapdragon NPU alone when there is one: Kronk's
// auto-tune takes it for a CPU. Chips llama.cpp's NPU code can't open fall
// back to the CPU.
func newKronk(files []string, vision string) (*kronk.Kronk, error) {
	const npu = "HTP0"
	load := func(opts ...model.Option) (*kronk.Kronk, error) {
		return kronk.New(append(opts, model.WithModelFiles(files), model.WithProjFile(vision))...)
	}
	if llama.GGMLBackendDeviceByName(npu) == 0 {
		return load(model.WithAutoTune(true))
	}
	if krn, err := load(model.WithDevices([]string{npu})); err == nil {
		return krn, nil
	}
	return load(model.WithDevices([]string{"CPU"}), model.WithAutoTune(true))
}

// serveHTTP answers an OpenAI Chat Completions request.
func (m *LocalModel) serveHTTP(w http.ResponseWriter, r *http.Request) {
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

// NewLocal returns an Agent for the local model c.Model, which m runs. ADK
// talks to m as to OpenAI's API, but in this process, with no port open.
func NewLocal(c Config, m *LocalModel) (*Agent, error) {
	llm, err := openaimodel.NewModel(context.Background(), c.Model.Name, &openaimodel.ClientConfig{
		// Any key: an empty one makes ADK send OPENAI_API_KEY from the environment.
		APIKey: "local", BaseURL: "http://local/v1", API: openaimodel.APIChatCompletions,
		HTTPClient: &http.Client{Transport: inProcess(m.serveHTTP)},
	})
	if err != nil {
		return nil, err
	}
	// Small models can repeat themselves until the window fills; cap the reply.
	gen := &genai.GenerateContentConfig{MaxOutputTokens: int32(min(1024, m.Window/4))}
	return newAgent(c, llm, gen, m.Window, personaSmall)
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
