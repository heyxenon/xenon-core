package bind

import (
	"cmp"
	"encoding/json"
	"errors"

	"github.com/heyxenon/xenon/libxenon/chats"
	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/thinking"
)

// useModel takes the model this device answers with from now on, e.g.
// {"provider":"anthropic","name":"claude-opus-5-5","key":"…"}, or {} for
// none. A turn already running ends with the model it began with. When the
// model can't be used, it fails and the model before stays. A local model
// loads in the background, since that can take minutes, and the event
// "model" says when it is in place or why it isn't.
func (x *Xenon) useModel(args string) (string, error) {
	var m thinking.Model
	if err := json.Unmarshal([]byte(args), &m); err != nil {
		return "", err
	}
	if m.Provider == thinking.Local {
		go x.load(m, x.choose())
		return "{}", nil
	}
	var agent *thinking.Agent
	if m.Name != "" {
		var err error
		if agent, _, err = x.newAgent(m); err != nil {
			return "", err
		}
	}
	x.use(agent, nil, m.Name, x.choose())
	return "{}", nil
}

// choose counts a model chosen, so a slow load doesn't replace one chosen
// after it, and returns its number.
func (x *Xenon) choose() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.chosen++
	return x.chosen
}

// load loads the model m, the choice numbered chosen, in the background and
// sends "model", with "error" if it failed: then the model before stays.
func (x *Xenon) load(m thinking.Model, chosen int) {
	agent, local, err := x.newAgent(m)
	if x.ctx.Err() != nil { // stopped while loading
		if local != nil {
			local.Close()
		}
		return
	}
	if err != nil {
		x.mu.Lock()
		if x.agent == nil {
			x.agentErr = err
		}
		x.mu.Unlock()
		x.send("model", map[string]string{"error": err.Error()})
		return
	}
	if x.use(agent, local, m.Name, chosen) {
		x.send("model", map[string]string{})
	}
}

// use puts agent, and local when it runs on this device, in place of the
// ones before, tells the other devices the model it answers with, named
// name, and closes the local model before, unless another model was chosen
// since: then it closes local and reports false.
func (x *Xenon) use(agent *thinking.Agent, local *thinking.LocalModel, name string, chosen int) bool {
	x.mu.Lock()
	latest := chosen == x.chosen
	closing := local // not wanted any more
	if latest {
		closing = x.local
		x.agent, x.local, x.agentErr = agent, local, nil
	}
	x.mu.Unlock()
	if closing != nil {
		closing.Close()
	}
	if latest {
		x.setState(func(s *network.State) { s.Model = name })
		x.chats.AgentChanged()
	}
	return latest
}

// thinker is this device's agent, or why it has none.
func (x *Xenon) thinker() (chats.Agent, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.agent == nil {
		return nil, cmp.Or(x.agentErr, errors.New("no model configured"))
	}
	return x.agent, nil
}
