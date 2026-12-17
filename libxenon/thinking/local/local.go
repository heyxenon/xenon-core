// Package local runs models on this device with llama.cpp's own
// llama-server, which the app ships.
package local

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/thinking/local/device"
)

// Provider is the provider for models that run on this device. A model's
// name is a GGUF source on Hugging Face, e.g. "unsloth/Qwen3.5-0.8B-GGUF:Q4_0".
const Provider = "local"

// Settings say how llama-server runs. Folder is the folder the app ships it
// in, Dir a short folder of the app's own for its socket, and Think has the
// model think before it answers; Config is xenon.jsonc's. Serve, when set, has the app run
// llama-server itself, as iOS allows no child processes. It returns a
// channel that gets why llama-server ended, as exitWhy says, and a func that
// stops it.
type Settings struct {
	Folder string
	Dir    string
	Think  bool
	Config Config
	Serve  func(args []string, port int) (ended <-chan string, stop func()) `json:"-"`
}

// Server is llama-server running a model on this device.
type Server struct {
	Window int // context window in tokens
	// Ended is closed once llama-server ended: closed, killed or crashed.
	Ended  <-chan struct{}
	client *http.Client // reaches llama-server through its socket
	saved  string       // the file llama-server keeps the warmed-up prompt in
	why    string       // set before Ended closes
	stop   func()
	config Config
}

// turn lets one llama-server run at a time, so the one before has ended and
// given its memory back before the next starts.
var turn = make(chan struct{}, 1)

// Start runs the model in f with llama-server, trying each chip in turn
// until one loads, and waits until the model answers. It first tries the
// chip the model last loaded on with this same llama-server, and the others
// only if that one fails. Cancelling ctx closes llama-server.
func Start(ctx context.Context, f Files, s Settings) (*Server, error) {
	file, llama := filepath.Join(filepath.Dir(f.Model), keptChip), s.build()
	kept := keptOn(file, llama)
	tries := func(yield func([]string) bool) {
		if kept != nil && !yield(kept) {
			return
		}
		for _, chip := range device.Chips(listed(ctx, s.Folder, seconds(s.Config.ListTimeoutSeconds)), s.Serve != nil) {
			if !slices.Equal(chip, kept) && !yield(chip) {
				return
			}
		}
	}
	var err error
	for chip := range tries {
		var server *Server
		if server, err = launch(ctx, f, s, chip); err == nil {
			err = server.waitUntilAnswering(ctx)
		}
		if err == nil {
			keep(file, llama, chip)
			server.restore(ctx)
			context.AfterFunc(ctx, server.Close)
			return server, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, err
}

// chipKept is the chip the model last loaded on and the llama-server it
// loaded with, as a file in the model's own folder keeps them.
type chipKept struct {
	Llama string   `json:"llamaServer"`
	Chip  []string `json:"chip"`
}

// keptOn is the chip file keeps, if it was kept with llama, or nil. An app
// update brings a new llama-server, which may run on a chip the old one
// couldn't, so then the chips are asked again.
func keptOn(file, llama string) []string {
	var k chipKept
	if b, err := os.ReadFile(file); err != nil || json.Unmarshal(b, &k) != nil || llama == "" || k.Llama != llama {
		return nil
	}
	return k.Chip
}

// keep keeps chip in file as the one the model loaded on with llama.
func keep(file, llama string, chip []string) {
	if b, err := json.Marshal(chipKept{llama, chip}); err == nil && llama != "" {
		_ = os.WriteFile(file, b, 0o600)
	}
}

// launch runs llama-server on chip and returns without waiting for it to
// load: Start waits for that in waitUntilAnswering, which can time out or
// see it crash. It waits its turn first, so the llama-server before has
// ended and given its memory back before flags reads how much is free. Once
// llama-server ends, launch gives the turn back.
func launch(ctx context.Context, f Files, s Settings, chip []string) (*Server, error) {
	// Wait for the turn: after a Stop and a quick Start, or a chip that
	// failed, the llama-server before may still be ending.
	select {
	case turn <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	socket := filepath.Join(s.Dir, socketName)
	// The window is sized to the memory free now, which the llama-server
	// before has given back.
	args, env, err := flags(f, s, chip, socket)
	if err != nil {
		<-turn
		return nil, err
	}
	// No llama-server uses this socket: the turn is ours.
	server, err := s.open(socket, args, env, func() { <-turn })
	if err != nil {
		<-turn
		return nil, err
	}
	server.saved = filepath.Join(filepath.Dir(f.Model), savedPrompt)
	return server, nil
}

// StartVoice runs Pocket TTS, the natural voice, on a llama-server of its
// own, speaking in voice, and waits until it has loaded: f.Model is its
// backbone and f.Picture the mmproj that holds its voices. It listens on a
// socket of its own, so it never takes the chat model's slot, and it doesn't
// wait for turn, which is for the chat model. Cancelling ctx closes it.
func StartVoice(ctx context.Context, f Files, voice string, s Settings) (*Server, error) {
	socket := filepath.Join(s.Dir, voiceSocket)
	server, err := s.open(socket, voiceFlags(f, voice, s.Config, socket), nil, func() {})
	if err != nil {
		return nil, err
	}
	loading, cancel := context.WithTimeout(ctx, seconds(s.Config.StartTimeoutSeconds))
	defer cancel()
	if err := server.waitUntilLoaded(ctx, loading); err != nil {
		return nil, err
	}
	context.AfterFunc(ctx, server.Close)
	return server, nil
}

// open runs llama-server with args, listening on socket, and returns at
// once. It deletes the socket a crashed xenon's llama-server left behind.
// Once llama-server ends, it calls ended and closes Ended.
func (s Settings) open(socket string, args, env []string, ended func()) (*Server, error) {
	// llama-server can't listen where a socket file is already there.
	os.Remove(socket)
	// A child process, or on the iPhone the app's own llama-server; why
	// gets why it ended, and stop ends it.
	why, stop, err := s.run(args, env)
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	// Every request reaches llama-server through its socket, not a port.
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", socket)
	}
	server := &Server{Ended: done, client: &http.Client{Transport: &http.Transport{DialContext: dial}}, stop: stop, config: s.Config}
	// Once it ends: keep why, call ended, and tell those waiting on Ended
	// (waitUntilLoaded, Close, bind's watch).
	go func() {
		server.why = <-why
		ended()
		close(done)
	}()
	return server, nil
}

// waitUntilAnswering waits until the model has loaded and answers, then
// reads its context window into Window. If either fails or takes longer than
// its StartTimeoutSeconds, it closes llama-server.
func (s *Server) waitUntilAnswering(ctx context.Context) error {
	loading, cancel := context.WithTimeout(ctx, seconds(s.config.StartTimeoutSeconds))
	defer cancel()
	if err := s.waitUntilLoaded(ctx, loading); err != nil {
		return err
	}
	var err error
	if s.Window, err = s.window(loading); err != nil {
		s.Close()
	}
	return err
}

// waitUntilLoaded waits until llama-server has loaded its model, as long as
// loading lets it; if loading ends first, it closes llama-server.
func (s *Server) waitUntilLoaded(ctx, loading context.Context) error {
	for !s.healthy(loading) {
		select {
		case <-s.Ended:
			return endedBy(s.why)
		case <-loading.Done():
			s.Close()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return &words.Word{Key: "model.never_answered"}
		case <-time.After(seconds(s.config.HealthPollSeconds)):
		}
	}
	return nil
}

// Client is the HTTP client that reaches llama-server, through its socket.
func (s *Server) Client() *http.Client {
	return s.client
}

func (s *Server) call(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://llama"+path, body)
	if err != nil {
		return nil, err
	}
	return s.client.Do(req)
}

// healthy says whether the model loaded and answers.
func (s *Server) healthy(ctx context.Context) bool {
	resp, err := s.call(ctx, http.MethodGet, "/health", nil)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// window is how many tokens the model holds, as llama-server fit it in memory.
func (s *Server) window(ctx context.Context) (int, error) {
	resp, err := s.call(ctx, http.MethodGet, "/props", nil)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var props struct {
		Settings struct {
			Window int `json:"n_ctx"`
		} `json:"default_generation_settings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&props); err != nil || props.Settings.Window == 0 {
		return 0, &words.Word{Key: "model.window_unknown"}
	}
	return props.Settings.Window, nil
}

// restore has llama-server read back the prompt it saved after the last
// start's warm-up, so this warm-up reads only what changed since. With no
// saved file it does nothing. If llama-server refuses the file, or ends while
// reading it, the file is deleted and the start goes on without it.
func (s *Server) restore(ctx context.Context) {
	if _, err := os.Stat(s.saved); err != nil {
		return
	}
	if code, err := s.slot(ctx, "restore", savedPrompt); ctx.Err() == nil && (err != nil || code != http.StatusOK) {
		os.Remove(s.saved)
	}
}

// Save has llama-server write the prompt it holds into a file, for the next
// start to read back. It writes to a ".part" file and renames it only once
// it is written in full, so a save cut short by a stop is never read back.
func (s *Server) Save(ctx context.Context) {
	if code, err := s.slot(ctx, "save", savedPrompt+".part"); err == nil && code == http.StatusOK {
		_ = os.Rename(s.saved+".part", s.saved)
	}
}

// slot has llama-server save or restore its one slot's prompt in file, and says how it answered.
func (s *Server) slot(ctx context.Context, action, file string) (int, error) {
	resp, err := s.call(ctx, http.MethodPost, "/slots/0?action="+action, strings.NewReader(`{"filename":"`+file+`"}`))
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}

// Close ends llama-server and waits until it ended.
func (s *Server) Close() {
	s.stop()
	<-s.Ended
}

// Why says why llama-server ended, once it ended by itself.
func (s *Server) Why() *words.Word {
	return endedBy(s.why)
}

// endedBy is the word for why llama-server ended, from exitWhy.
func endedBy(why string) *words.Word {
	switch why {
	case "memory":
		return &words.Word{Key: "model.closed_for_memory"}
	case "crashed":
		return &words.Word{Key: "model.crashed"}
	}
	return &words.Word{Key: "model.ended"}
}
