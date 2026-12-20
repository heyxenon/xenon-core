package bind

import (
	"errors"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
	"github.com/heyxenon/xenon-core/libxenon/thinking/lend"
	"github.com/heyxenon/xenon-core/libxenon/thinking/local"
)

// borrowWindow is what a borrowed model is taken to hold until its lender
// says, as at launch: small, so the chat and its tools fit any model.
const borrowWindow = 8192

// lending says whether this device lends the model it runs to its other
// devices. It does unless the person turned it off: only their own devices
// can borrow it, only while it runs, and one call at a time.
func (x *Xenon) lending() bool {
	_, err := os.Stat(x.lendOffFile())
	return err != nil
}

// setLending answers the call "lending.set" {"on":false}.
func (x *Xenon) setLending(on bool) error {
	var err error
	if on {
		if err = os.Remove(x.lendOffFile()); errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
	} else {
		err = os.WriteFile(x.lendOffFile(), nil, 0o600)
	}
	if err != nil {
		return err
	}
	x.local.mu.Lock()
	defer x.local.mu.Unlock()
	x.lendNow()
	return nil
}

func (x *Xenon) lendOffFile() string {
	return filepath.Join(x.dir, "lend-off")
}

// lendNow tells the other devices the model this device lends now, if any.
// x.local.mu is held, or nothing else runs yet.
func (x *Xenon) lendNow() {
	x.mu.Lock()
	model, agentErr := x.model, x.agentErr
	x.mu.Unlock()
	var lent network.Lent
	if x.lending() && model.Provider == local.Provider {
		lent = network.Lent{Model: model.Name, State: lentState(agentErr)}
		if x.local.server != nil && lent.State == "ready" {
			lent.Window = x.local.server.Window
		}
	}
	x.setState(func(s *network.State) {
		busy := s.Lends.Busy && lent.State == "ready"
		s.Lends = lent
		s.Lends.Busy = busy
	})
}

// lentState is how a model on this device is, by why it doesn't answer.
func lentState(agentErr error) string {
	var said *words.Word
	switch {
	case agentErr == nil:
		return "ready"
	case errors.As(agentErr, &said) && localStates[said.Key] != "":
		return localStates[said.Key]
	}
	return "stopped"
}

// lendable is the client that reaches the model this device lends, for a
// call from another device.
func (x *Xenon) lendable() (*http.Client, error) {
	if !x.lending() {
		return nil, lend.ErrNotLending
	}
	x.local.mu.Lock()
	defer x.local.mu.Unlock()
	if x.local.server == nil {
		return nil, lend.ErrStopped
	}
	return x.local.server.Client(), nil
}

// lendBusy tells the other devices while a call of theirs runs here.
func (x *Xenon) lendBusy(busy bool) {
	x.setState(func(s *network.State) { s.Lends.Busy = busy && s.Lends.Model != "" })
}

// lentWindow is the window device says the model it lends holds, or borrowWindow.
func (x *Xenon) lentWindow(device, model string) int {
	if node, err := x.node(); err == nil {
		if lent := node.StateOf(device).Lends; lent.Model == model && lent.Window > 0 {
			return lent.Window
		}
	}
	return borrowWindow
}

// borrow is an agent that answers with c.Model, which device lends, holding window tokens.
func (x *Xenon) borrow(c thinking.Config, device string, window int) (*thinking.Agent, error) {
	agent, err := thinking.Borrowed(c, lend.Client(x.node, device), window)
	if err == nil {
		x.mu.Lock()
		x.borrowedWindow = window
		x.mu.Unlock()
	}
	return agent, err
}

// followWindow builds the borrowed model's agent again once its lender
// says a window other than the one it was built with. A running turn keeps
// the agent it began with.
func (x *Xenon) followWindow(peers []network.Peer) {
	x.mu.Lock()
	who, built := whoAnswers{Model: x.model, ThinkOn: x.answerer}, x.borrowedWindow
	x.mu.Unlock()
	device, ok := lend.DeviceOf(who.Provider)
	if !ok {
		return
	}
	i := slices.IndexFunc(peers, func(p network.Peer) bool { return p.Name == device })
	if i < 0 || peers[i].State.Lends.Model != who.Name || peers[i].State.Lends.Window == built || peers[i].State.Lends.Window == 0 {
		return
	}
	c, err := x.agentConfig(who.Model)
	if err != nil {
		return
	}
	agent, err := x.borrow(c, device, peers[i].State.Lends.Window)
	if err != nil {
		return
	}
	x.local.mu.Lock()
	defer x.local.mu.Unlock()
	if x.chosen() == who { // not chosen anew meanwhile
		x.use(who, agent, nil)
	}
}

// borrowedStatus is the word for model, which device lends, given the
// peers: offline, not lent, stopped or starting there, or {} when it answers.
func borrowedStatus(model thinking.Model, device, shown string, peers []network.Peer) words.Word {
	i := slices.IndexFunc(peers, func(p network.Peer) bool { return p.Name == device })
	if i < 0 || !peers[i].Online || peers[i].State.Platform == "" {
		return words.Word{Key: "chat.offline", Args: words.Args{"device": shown}}
	}
	key := ""
	switch lent := peers[i].State.Lends; {
	case lent.Model != model.Name:
		key = "model.not_lent"
	case lent.State == "stopped":
		key = "model.stopped_on"
	case lent.State == "starting":
		key = "model.starting_on"
	default:
		return words.Word{}
	}
	return words.Word{Key: key, Args: words.Args{"device": shown}}
}

// followLenders tells the app the sources again when what the peers lend changed.
func (x *Xenon) followLenders(peers []network.Peer) {
	lent := map[string]network.Lent{}
	for _, p := range peers {
		if p.Online && p.State.Lends.Model != "" {
			lent[p.Name] = p.State.Lends
		}
	}
	x.mu.Lock()
	same := maps.Equal(lent, x.lentSeen)
	x.lentSeen = lent
	x.mu.Unlock()
	if !same {
		x.tellSources()
		x.followWindow(peers)
	}
}
