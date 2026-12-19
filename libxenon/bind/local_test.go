package bind

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"charm.land/catwalk/v3/pkg/catwalk"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon-core/libxenon/bind/bindtest"
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
	"github.com/heyxenon/xenon-core/libxenon/thinking/local"
	"github.com/heyxenon/xenon-core/libxenon/voice"
)

// TestMain runs standIn in place of the tests when XENON_STAND_IN is set, so
// a test can run this binary as llama-server.
func TestMain(m *testing.M) {
	if dir := os.Getenv("XENON_STAND_IN"); dir != "" {
		standIn(dir, os.Args[1:])
		return
	}
	os.Exit(m.Run())
}

// standIn is a stand-in llama-server. It lists one GPU, which fails to
// start a model. On the CPU it answers every chat with "hi", streamed when
// asked to, crashes halfway through answering "Die?", and saves and
// restores its prompt, refusing a file it didn't write. As the natural
// voice, it says anything as 0.1 s of quiet. It writes its process id into
// dir/pid, and each chat, save and restore into dir/calls.
func standIn(dir string, args []string) {
	flag := func(name string) string {
		if i := slices.Index(args, name); i >= 0 && i+1 < len(args) {
			return args[i+1]
		}
		return ""
	}
	switch {
	case slices.Contains(args, "--list-devices"):
		fmt.Println("Available devices:\n  GPU0: stand-in (0 MiB, 0 MiB free)")
		return
	case flag("--device") != "none" && flag("--tts-voice") == "": // llama-server's own pick, the GPU
		os.Exit(1)
	}
	_ = os.WriteFile(filepath.Join(dir, "pid"), []byte(strconv.Itoa(os.Getpid())), 0o600)
	called := func(what string) {
		calls, _ := os.OpenFile(filepath.Join(dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		fmt.Fprintln(calls, what)
		calls.Close()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /slots/0", func(w http.ResponseWriter, r *http.Request) {
		var file struct{ Filename string }
		_ = json.NewDecoder(r.Body).Decode(&file)
		path, action := filepath.Join(flag("--slot-save-path"), file.Filename), r.URL.Query().Get("action")
		called(action)
		if saved, _ := os.ReadFile(path); action == "restore" && string(saved) != "prompt" {
			http.Error(w, "Unable to restore slot", http.StatusBadRequest)
		} else if action == "save" {
			_ = os.WriteFile(path, []byte("prompt"), 0o600)
		}
	})
	mux.HandleFunc("GET /health", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("POST /tts", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, 4*voice.SpeechRate/10))
	})
	mux.HandleFunc("GET /props", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"default_generation_settings":{"n_ctx":4096}}`)
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		called("chat")
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		if strings.Contains(string(body), "Die?") {
			_, _ = io.WriteString(w, `data: {"id":"1","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"h"}}]}`+"\n\n")
			w.(http.Flusher).Flush()
			os.Exit(1)
		}
		_, _ = io.WriteString(w, `data: {"id":"1","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	})
	if ln, err := net.Listen("unix", flag("--host")); err == nil {
		_ = http.Serve(ln, mux)
	}
}

// modelApp hears the status word, each turn's end, the reply's text, what
// talk said of it, in either voice, and how hearing goes.
type modelApp struct {
	bindtest.Host
	status  chan string // each status word's key, "" when the model answers
	turns   chan turnEnd
	reply   chan string
	spoke   chan string    // what talk said in the device voice
	speech  chan int       // bytes of the natural voice's sound
	hearing chan string    // each "hearing" event
	heard   chan time.Time // when each finished line was heard
}

func (a *modelApp) heardAt() <-chan time.Time { return a.heard }

func (a *modelApp) Speech(pcm []byte) {
	select {
	case a.speech <- len(pcm):
	default:
	}
}

type turnEnd struct{ State, Error string }

func (a *modelApp) Event(topic, body string) {
	switch topic {
	case "status":
		var w words.Word
		_ = json.Unmarshal([]byte(body), &w)
		a.status <- w.Key
	case "turn":
		var t turnEnd
		_ = json.Unmarshal([]byte(body), &t)
		if t.State != "running" {
			a.turns <- t
		}
	case "heard":
		if strings.Contains(body, `"done":true`) {
			select {
			case a.heard <- time.Now():
			default:
			}
		}
	case "hearing":
		select {
		case a.hearing <- body:
		default:
		}
	case "speak":
		var said struct{ Text string }
		_ = json.Unmarshal([]byte(body), &said)
		a.spoke <- said.Text
	case "step":
		var s struct{ Parts []*genai.Part }
		_ = json.Unmarshal([]byte(body), &s)
		for _, p := range s.Parts {
			a.reply <- p.Text
		}
	}
}

// onThisDevice is a device that never joined the network, its app, its
// folder, and the model on it, the stand-in llama-server, chosen as it
// starts. Its folder holds the stand-in's models Q4_0 and Q8_0.
func onThisDevice(t *testing.T) (*Xenon, *modelApp, string) {
	dir, folder := t.TempDir(), t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	name := "llama-server"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	_ = os.WriteFile(filepath.Join(folder, name), program, 0o700)
	t.Setenv("XENON_STAND_IN", dir)
	for _, quant := range []string{"Q4_0", "Q8_0"} {
		downloaded := filepath.Join(dir, "localmodels", "stand-in", quant)
		_ = os.MkdirAll(downloaded, 0o700)
		_ = os.WriteFile(filepath.Join(downloaded, "stand-in-"+quant+".gguf"), nil, 0o600)
	}
	// A crashed xenon's llama-server left its socket behind.
	_ = os.WriteFile(filepath.Join(dir, "llama.sock"), nil, 0o600)
	d := device{Dir: dir, Files: t.TempDir(), Zone: "UTC", Libs: folder, Model: whoAnswers{Model: thinking.Model{Provider: local.Provider, Name: "stand-in:Q4_0"}}}
	settings, _ := json.Marshal(d)
	app := &modelApp{status: make(chan string, 100), turns: make(chan turnEnd, 10), reply: make(chan string, 100), spoke: make(chan string, 100), speech: make(chan int, 100), hearing: make(chan string, 100), heard: make(chan time.Time, 100)}
	x, err := New(string(settings), app)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Stop)
	x.chats.Ready() // off the network, as Start does
	return x, app, dir
}

// call makes the call name, which must work.
func call(t *testing.T, x *Xenon, name, args string) string {
	t.Helper()
	got, err := x.Call(name, args)
	if err != nil {
		t.Fatalf("%s %s: %v", name, args, err)
	}
	return got
}

// becomes waits for the status word key, "" for answering.
func becomes(t *testing.T, app *modelApp, key string) {
	t.Helper()
	for timeout := time.After(10 * time.Second); ; {
		select {
		case got := <-app.status:
			if got == key {
				return
			}
		case <-timeout:
			t.Fatalf("the status never was %q", key)
		}
	}
}

// calls waits until llama-server was called for want since it was last
// asked.
func calls(t *testing.T, dir string, want ...string) {
	t.Helper()
	var got []byte
	for range 100 {
		if got, _ = os.ReadFile(filepath.Join(dir, "calls")); string(got) == strings.Join(want, "\n")+"\n" {
			os.Remove(filepath.Join(dir, "calls"))
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("llama-server was called for %q, want %q", got, want)
}

// asks sends text in a new chat and waits for the turn to end, with the
// reply it streamed and its error.
func asks(t *testing.T, x *Xenon, app *modelApp, text string) (string, string) {
	t.Helper()
	call(t, x, "send", `{"text":"`+text+`"}`)
	select {
	case end := <-app.turns:
		var reply strings.Builder
		for len(app.reply) > 0 {
			reply.WriteString(<-app.reply)
		}
		return reply.String(), end.Error
	case <-time.After(10 * time.Second):
		t.Fatal("the turn never ended")
	}
	return "", ""
}

// refused checks that sending gets the word key.
func refused(t *testing.T, x *Xenon, key string) {
	t.Helper()
	_, err := x.Call("send", `{"text":"hi"}`)
	if w := words.Of(fmt.Sprint(err)); w == nil || w.Key != key {
		t.Fatalf("sending got %v, want %s", err, key)
	}
}

// pid is the stand-in llama-server's process id.
func pid(t *testing.T, dir string) int {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(dir, "pid"))
	n, err := strconv.Atoi(string(b))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// TestLocalModelLifecycle starts, kills and stops the stand-in llama-server.
// The model starts stopped, falls back from the GPU to the CPU and answers
// on its socket, though a crashed xenon left a socket file there. The prompt
// saved after the warm-up is restored at the next start, and a file
// llama-server refuses means a fresh start. A kill reads as the system
// freeing memory (a crash on Windows). Sending says why the model can't
// answer while it is stopped, starting or killed.
func TestLocalModelLifecycle(t *testing.T) {
	x, app, dir := onThisDevice(t)
	refused(t, x, "model.stopped")
	if got := x.status(nil); got.Key != "model.stopped" {
		t.Fatalf("the status at launch is %q", got.Key)
	}

	call(t, x, "start_model", "{}")
	becomes(t, app, "model.starting")
	becomes(t, app, "")
	calls(t, dir, "chat", "save")
	if reply, err := asks(t, x, app, "Hello?"); reply != "hi" || err != "" {
		t.Fatalf("the model answered %q, %q", reply, err)
	}
	calls(t, dir, "chat")

	p, _ := os.FindProcess(pid(t, dir))
	_ = p.Kill()
	// Windows kills no program for memory, and a kill there ends with an
	// exit code, as a crash does.
	killed := "model.closed_for_memory"
	if runtime.GOOS == "windows" {
		killed = "model.crashed"
	}
	becomes(t, app, killed)
	refused(t, x, killed)

	call(t, x, "start_model", "{}")
	becomes(t, app, "")
	calls(t, dir, "restore", "chat", "save")
	call(t, x, "stop_model", "{}")
	becomes(t, app, "model.stopped")
	refused(t, x, "model.stopped")

	_ = os.WriteFile(filepath.Join(dir, "localmodels", "stand-in", "Q4_0", "prompt.slot"), []byte("another llama.cpp's"), 0o600)
	call(t, x, "start_model", "{}")
	refused(t, x, "model.starting")
	becomes(t, app, "")
	calls(t, dir, "restore", "chat", "save")
}

// A turn the model on this device drops halfway ends saying the model
// stopped, not with a broken connection.
func TestLocalModelGone(t *testing.T) {
	x, app, dir := onThisDevice(t)
	call(t, x, "start_model", "{}")
	becomes(t, app, "")
	calls(t, dir, "chat", "save")
	if _, err := asks(t, x, app, "Die?"); words.Of(err) == nil || words.Of(err).Key != "chat.model_gone" {
		t.Fatalf("the turn ended with %q", err)
	}
}

// Choosing models through "model": the same model on this device with
// another device to think on keeps llama-server running, another model on
// this device takes its place, and a cloud model closes it.
func TestChoosingModels(t *testing.T) {
	x, app, dir := onThisDevice(t)
	call(t, x, "model", `{"provider":"local","name":"stand-in:Q8_0"}`)
	becomes(t, app, "model.starting")
	becomes(t, app, "")
	calls(t, dir, "chat", "save")
	first := pid(t, dir)

	call(t, x, "model", `{"provider":"local","name":"stand-in:Q8_0","thinkOn":"mac"}`)
	if x.answererName() != "mac" || pid(t, dir) != first || !running(first) {
		t.Fatalf("thinking on mac moved llama-server from %d to %d, running %v", first, pid(t, dir), running(first))
	}

	call(t, x, "model", `{"provider":"local","name":"stand-in:Q4_0"}`)
	becomes(t, app, "model.starting")
	becomes(t, app, "")
	calls(t, dir, "chat", "save")
	second := pid(t, dir)
	if second == first || running(first) {
		t.Fatalf("the second model's llama-server is %d, the first's %d still running %v", second, first, running(first))
	}

	for _, p := range thinking.Models() {
		if p.ID == "anthropic" {
			call(t, x, "model", `{"provider":"anthropic","name":"`+p.Models[0].ID+`","key":"k"}`)
		}
	}
	for start := time.Now(); running(second); time.Sleep(50 * time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatal("llama-server runs on with a cloud model chosen")
		}
	}
}

// Removing a model on this device deletes its files, and those of a
// download cut off, so it is no longer listed as downloaded; the one in use,
// and an ID that isn't listed, are refused.
func TestRemovingALocalModel(t *testing.T) {
	x, _, dir := onThisDevice(t)
	x.thinking.LocalModels = []thinking.LocalModel{{Model: catwalk.Model{ID: "stand-in:Q4_0", Name: "Stand-in"}}, {Model: catwalk.Model{ID: "stand-in:Q8_0", Name: "Stand-in 8"}}}
	listed := func() (ids []string) {
		for _, s := range x.sourceList() {
			ids = append(ids, s.ID)
		}
		return ids
	}
	if got := listed(); !slices.Equal(got, []string{"local:stand-in:Q4_0", "local:stand-in:Q8_0"}) {
		t.Fatalf("listed %v", got)
	}
	if _, err := x.Call("source.remove", `{"id":"local:stand-in:Q4_0"}`); err == nil {
		t.Fatal("removed the model in use")
	}
	for _, id := range []string{"local:../localmodels/stand-in:Q8_0", "local:x:..", "local:unsloth:", "local:a/b:../../c"} {
		if _, err := x.Call("source.remove", `{"id":"`+id+`"}`); err == nil {
			t.Errorf("removed %s, which isn't listed", id)
		}
	}
	if got := listed(); len(got) != 2 {
		t.Fatalf("an ID that isn't listed removed a model: %v", got)
	}
	if err := os.MkdirAll(filepath.Join(dir, "localmodels", "stand-in", "Q8_0.part"), 0o700); err != nil { // a newer download, cut off
		t.Fatal(err)
	}
	call(t, x, "source.remove", `{"id":"local:stand-in:Q8_0"}`)
	for _, gone := range []string{"Q8_0", "Q8_0.part"} {
		if _, err := os.Stat(filepath.Join(dir, "localmodels", "stand-in", gone)); !os.IsNotExist(err) {
			t.Fatalf("%s is still there: %v", gone, err)
		}
	}
	if got := listed(); !slices.Equal(got, []string{"local:stand-in:Q4_0"}) {
		t.Fatalf("listed %v after removing Q8_0", got)
	}
}
