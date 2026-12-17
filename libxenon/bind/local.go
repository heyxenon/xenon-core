package bind

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"sync"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
	"github.com/heyxenon/xenon-core/libxenon/thinking/local"
	"github.com/heyxenon/xenon-core/libxenon/voice"
)

// A model on this device is stopped until it is chosen or started, and
// x.agentErr says how it is while it doesn't answer.
var (
	wordStopped  = &words.Word{Key: "model.stopped"}
	wordStarting = &words.Word{Key: "model.starting"}
)

// localModel is the llama-server this device runs its model on, while the
// model in use is local and starting or running.
type localModel struct {
	mu     sync.Mutex         // one start, stop or end at a time; taken before x.mu, never under it
	cancel context.CancelFunc // while it starts or runs; cancelling closes llama-server
	server *local.Server      // while it runs
	ahead  *voice.Ahead       // while it runs: talk reads the person's words into it
	ended  chan string        // iPhone: why the app's llama-server ended, under x.mu
}

// chooseLocal answers the call "model" for a model on this device: it
// starts it, unless it is the model in use, which keeps running as it is.
func (x *Xenon) chooseLocal(who whoAnswers) (string, error) {
	x.local.mu.Lock()
	defer x.local.mu.Unlock()
	x.mu.Lock()
	same, agent, agentErr := x.model == who.Model, x.agent, x.agentErr
	x.mu.Unlock()
	if same {
		x.tellLocal(who, agent, agentErr)
		return "{}", nil
	}
	x.stopLocal()
	x.startLocal(who)
	return "{}", nil
}

// startModel answers the call "start_model": it starts the model on this
// device in use, unless it is starting or running.
func (x *Xenon) startModel() (string, error) {
	x.local.mu.Lock()
	defer x.local.mu.Unlock()
	who := x.chosen()
	if who.Provider != local.Provider {
		return "", &words.Word{Key: "model.nothing_answers"}
	}
	if x.local.cancel == nil {
		x.startLocal(who)
	}
	return "{}", nil
}

// stopModel answers the call "stop_model": it stops the model on this
// device in use.
func (x *Xenon) stopModel() (string, error) {
	x.local.mu.Lock()
	defer x.local.mu.Unlock()
	if who := x.chosen(); who.Provider == local.Provider {
		x.stopLocal()
		x.tellLocal(who, nil, wordStopped)
	}
	return "{}", nil
}

// startLocal starts who's model in the background: it can take minutes to
// download and load. x.local.mu is held.
func (x *Xenon) startLocal(who whoAnswers) {
	ctx, cancel := context.WithCancel(x.ctx)
	x.local.cancel = cancel
	x.tellLocal(who, nil, wordStarting)
	go x.load(ctx, who.Model)
}

// stopLocal closes llama-server, or stops it starting. x.local.mu is held.
func (x *Xenon) stopLocal() {
	if x.local.cancel != nil {
		x.local.cancel() // which closes llama-server
	}
	x.local.cancel, x.local.server, x.local.ahead = nil, nil, nil
}

// load runs m on this device and has it answer, unless it was stopped
// meanwhile. Until it answers, why it doesn't is a word.
func (x *Xenon) load(ctx context.Context, m thinking.Model) {
	agent, server, err := x.runLocal(ctx, m)
	var ahead *voice.Ahead
	if err == nil {
		ahead = voice.NewAhead(ctx, server.Client(), agent.Request, x.voice)
	}
	x.local.mu.Lock()
	defer x.local.mu.Unlock()
	if ctx.Err() != nil {
		return // stopped, which closed llama-server
	}
	if err != nil {
		var said *words.Word
		if !errors.As(err, &said) {
			err = &words.Word{Key: "model.didnt_start", Args: words.Args{"why": err.Error()}}
		}
		x.stopLocal()
		x.tellLocal(x.chosen(), nil, err)
		return
	}
	x.local.server, x.local.ahead = server, ahead
	x.tellLocal(x.chosen(), agent, nil)
	go x.watch(server)
	go func() {
		_ = agent.Warm(ctx)
		server.Save(ctx)
	}()
}

// ahead is the model this device runs, while it answers this device's
// chats, for talk to read the person's words into.
func (x *Xenon) ahead() *voice.Ahead {
	x.local.mu.Lock()
	ahead := x.local.ahead
	x.local.mu.Unlock()
	if answerer := x.answererName(); answerer != "" && answerer != x.deviceName() {
		return nil
	}
	return ahead
}

// runLocal downloads m if it isn't here yet, saying how far along it is,
// then runs it with llama-server. On iOS the app runs llama-server itself
// (iOS allows no child processes), so Settings.Serve hands that to the app,
// and the socket is in the app's tmp folder, as its data folder is too deep
// for a socket's path.
func (x *Xenon) runLocal(ctx context.Context, m thinking.Model) (*thinking.Agent, *local.Server, error) {
	files, err := local.Download(ctx, x.dir, m.Name, func(percent int) { x.downloaded(ctx, percent) })
	if err != nil {
		return nil, nil, err
	}
	s := local.Settings{Folder: x.libs, Dir: x.dir, Think: m.Think, Config: x.thinking.Local}
	if runtime.GOOS == "ios" {
		s.Serve, s.Dir = x.serveOnApp, os.TempDir()
	}
	server, err := local.Start(ctx, files, s)
	if err != nil {
		return nil, nil, err
	}
	c, err := x.agentConfig(m)
	if err != nil {
		server.Close()
		return nil, nil, err
	}
	agent, err := thinking.Local(c, server)
	if err != nil {
		server.Close()
		return nil, nil, err
	}
	return agent, server, nil
}

// downloaded tells the app how far along the download is, unless the
// model was stopped meanwhile.
func (x *Xenon) downloaded(ctx context.Context, percent int) {
	x.local.mu.Lock()
	defer x.local.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	x.mu.Lock()
	x.agentErr = &words.Word{Key: "model.downloading", Args: words.Args{"percent": percent}}
	x.mu.Unlock()
	x.tellStatus()
	x.tellSources()
}

// watch stops the model once llama-server ends by itself, as when the
// system closes it for memory or it crashes, and says why.
func (x *Xenon) watch(server *local.Server) {
	<-server.Ended
	x.local.mu.Lock()
	defer x.local.mu.Unlock()
	if x.local.server != server || x.ctx.Err() != nil {
		return
	}
	x.stopLocal()
	x.tellLocal(x.chosen(), nil, server.Why())
}

// tellLocal puts who in place with agent, or why it has none, and tells
// the app.
func (x *Xenon) tellLocal(who whoAnswers, agent *thinking.Agent, agentErr error) {
	x.use(who, agent, agentErr)
	x.tellStatus()
	x.tellSources()
}

// chosen is who answers now.
func (x *Xenon) chosen() whoAnswers {
	x.mu.Lock()
	defer x.mu.Unlock()
	return whoAnswers{Model: x.model, ThinkOn: x.answerer}
}

// closeLocal closes llama-server and waits until it has ended, so it never
// outlives the app.
func (x *Xenon) closeLocal() {
	x.local.mu.Lock()
	server := x.local.server
	x.local.mu.Unlock()
	if server != nil {
		server.Close()
	}
}

// iPhone: the app runs llama-server itself and says when it ended.

// serveOnApp has the app run llama-server with args. The app gets the event
// "serve_model" {"args":[…]} to start it and "stop_model_server"
// {"port":…} to stop it, and calls "model_ended" once it has ended.
func (x *Xenon) serveOnApp(args []string, port int) (<-chan string, func()) {
	ended := make(chan string, 1)
	x.mu.Lock()
	x.local.ended = ended
	x.mu.Unlock()
	x.send("serve_model", map[string]any{"args": args})
	return ended, func() { x.send("stop_model_server", map[string]int{"port": port}) }
}

// modelEnded answers the app's call "model_ended" {"why":"…"}, which says
// why its llama-server ended, in local's words: "memory", "crashed", or ""
// when it exited cleanly.
func (x *Xenon) modelEnded(args string) (string, error) {
	var in struct{ Why string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.local.ended != nil {
		x.local.ended <- in.Why
		x.local.ended = nil
	}
	return "{}", nil
}
