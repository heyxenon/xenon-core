package thinking

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"sync"

	"charm.land/catwalk/v3/pkg/catwalk"
	"github.com/ardanlabs/kronk/sdk/kronk"
	"github.com/ardanlabs/kronk/sdk/kronk/model"
	"github.com/ardanlabs/kronk/sdk/tools/libs"
	"github.com/ardanlabs/kronk/sdk/tools/models"
)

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

// serveLocal loads a GGUF model with Kronk, downloading the model into dir
// first if needed, and serves it as OpenAI Chat Completions inside this process.
// llama.cpp is loaded from libs, or downloaded for this machine if libs is empty.
func serveLocal(dir, libs, source string) (*localModel, error) {
	ctx := context.Background()
	base := filepath.Join(dir, "localmodels")
	if err := loadLibs(ctx, base, libs); err != nil {
		return nil, err
	}
	store, err := models.NewWithPaths(base)
	if err != nil {
		return nil, err
	}
	files, err := store.Download(ctx, kronk.DiscardLogger, source)
	if err != nil {
		return nil, err
	}
	krn, err := kronk.New(model.WithModelFiles(files.ModelFiles), model.WithAutoTune(true))
	if err != nil {
		return nil, err
	}
	ln := newPipeListener()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req model.D
		dec := json.NewDecoder(r.Body)
		dec.UseNumber()
		if err := dec.Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		req["enable_thinking"] = false // on a CPU, thinking can use up the whole reply
		if _, err := krn.ChatStreamingHTTP(r.Context(), w, model.MapToModelD(req)); err != nil && !errors.Is(err, kronk.ErrResponseCommitted) {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})}
	go srv.Serve(ln)

	return &localModel{
		client: &http.Client{Transport: &http.Transport{DialContext: ln.dial}},
		window: krn.ModelConfig().ContextWindow(),
		close: func() {
			srv.Close()
			krn.Unload(context.Background())
		},
	}, nil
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
	if dir == "" {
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

// pipeListener serves HTTP over in-memory pipes: each dial hands the server
// the other end of a net.Pipe, so requests never leave the process.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *pipeListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-l.closed:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr { return pipeAddr{} }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "localmodels" }
