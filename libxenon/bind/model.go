package bind

import (
	"cmp"
	"encoding/json"
	"errors"

	"github.com/heyxenon/xenon/libxenon/chats"
	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/thinking"
)

// whoAnswers is who answers the chats this device would answer itself: the
// device ThinkOn names, if any, else this device's own model.
type whoAnswers struct {
	thinking.Model
	ThinkOn string `json:"thinkOn"`
}

// useModel takes who answers from now on, e.g.
// {"provider":"anthropic","name":"claude-opus-5-5","key":"…"},
// {"thinkOn":"mac"}, or {} for nobody. A turn already running ends with the
// model it began with. When the model can't be used, it fails and who
// answered before still does. A local model loads in the background, since
// that can take minutes, and the event "model" says when it is in place or
// why it isn't.
func (x *Xenon) useModel(args string) (string, error) {
	var who whoAnswers
	if err := json.Unmarshal([]byte(args), &who); err != nil {
		return "", err
	}
	if who.Provider == thinking.Local {
		x.setThinkOn(who.ThinkOn)
		go x.load(who.Model, x.choose())
		return "{}", nil
	}
	var agent *thinking.Agent
	if who.Name != "" {
		var err error
		if agent, _, err = x.newAgent(who.Model); err != nil {
			return "", err
		}
	}
	x.setThinkOn(who.ThinkOn)
	x.use(agent, nil, who.Name, x.choose())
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

// setThinkOn names the device that answers the chats this one would, or ""
// for this one.
func (x *Xenon) setThinkOn(device string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.thinkOn = device
}

// thinksOn names the device that answers the chats this one would, or "".
func (x *Xenon) thinksOn() string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.thinkOn
}
