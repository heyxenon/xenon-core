package thinking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"charm.land/catwalk/v3/pkg/catwalk"
	"github.com/ardanlabs/kronk/sdk/kronk"
	"github.com/ardanlabs/kronk/sdk/kronk/hf"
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

// quant finds the quantization in a GGUF file name, e.g. "Q4_K_M" in
// "Q4_K_M/Qwen3-8B-Q4_K_M-00001-of-00002.gguf".
var quant = regexp.MustCompile(`(?i)[-.]((?:UD-)?(?:[IT]?Q\d|MXFP4|B?F16|F32)\w*)(?:-\d+-of-\d+)?\.gguf$`)

var (
	libsMu    sync.Mutex
	libsReady bool
)

// LocalSource is where a local model comes from: Model is a GGUF source on
// Hugging Face, downloaded into Dir. llama.cpp is loaded from Libs, or
// downloaded for this machine if Libs is empty.
type LocalSource struct{ Dir, Libs, Model string }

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

// SearchModels returns the Hugging Face repos with GGUF files that match
// query, most relevant first.
func SearchModels(ctx context.Context, query string) ([]string, error) {
	return hf.NewDefaultClient().SearchModels(ctx, "", query)
}

// Quants returns the quantizations in a Hugging Face repo as sources for
// LoadLocal, e.g. "unsloth/Qwen3.5-0.8B-GGUF:Q4_0".
func Quants(ctx context.Context, repo string) ([]string, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, fmt.Errorf("%q is not an owner/name repo", repo)
	}
	meta, err := hf.NewDefaultClient().ModelMeta(ctx, owner, name, "")
	if err != nil {
		return nil, err
	}
	sources := []string{}
	for _, f := range meta.Siblings {
		m := quant.FindStringSubmatch(f)
		if m == nil || strings.Contains(strings.ToLower(f), "mmproj") { // mmproj: vision files
			continue
		}
		if s := repo + ":" + m[1]; !slices.Contains(sources, s) {
			sources = append(sources, s)
		}
	}
	return sources, nil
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

// inProcess is a transport that answers each request with serve, in this
// process, streaming the response as serve writes it.
type inProcess http.HandlerFunc

func (serve inProcess) RoundTrip(r *http.Request) (*http.Response, error) {
	body, write := io.Pipe()
	w := &streamed{header: http.Header{}, body: write, started: make(chan struct{})}
	go func() {
		serve(w, r)
		w.WriteHeader(http.StatusOK) // in case serve wrote nothing
		write.Close()
	}()
	<-w.started
	return &http.Response{Status: fmt.Sprintf("%d %s", w.status, http.StatusText(w.status)), StatusCode: w.status, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: w.header, Body: body, ContentLength: -1, Request: r}, nil
}

// streamed is the response serve writes for inProcess: its header and
// status once it starts, then its body through a pipe.
type streamed struct {
	header  http.Header
	status  int
	body    *io.PipeWriter
	started chan struct{} // closed once the status is set
	once    sync.Once
}

func (s *streamed) Header() http.Header { return s.header }

func (s *streamed) WriteHeader(status int) {
	s.once.Do(func() {
		s.status = status
		close(s.started)
	})
}

func (s *streamed) Write(b []byte) (int, error) {
	s.WriteHeader(http.StatusOK)
	return s.body.Write(b)
}

// Flush does nothing: each write reaches the reader as it is made.
func (s *streamed) Flush() {}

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
