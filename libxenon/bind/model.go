package bind

import (
	"encoding/json"
	"slices"

	"github.com/heyxenon/xenon/libxenon/chats"
	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/thinking"
)

// models answers with catwalk's providers and those of the accounts signed in here.
func (x *Xenon) models() (string, error) {
	providers := thinking.Models()
	for _, a := range x.accounts {
		if !a.SignedIn() {
			continue
		}
		offered, err := a.Models(x.ctx)
		if err != nil {
			return "", err
		}
		providers = append(providers, thinking.AccountProvider(a.Provider, offered))
	}
	return reply(providers, nil)
}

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
		go x.load(who.Model, x.choose(who.Model))
		x.tellStatus()
		x.tellSources()
		return "{}", nil
	}
	var agent *thinking.Agent
	if who.Name != "" {
		typed := who.Key
		who.Model = x.withSavedKey(who.Model)
		var err error
		if agent, _, err = x.newAgent(who.Model); err != nil {
			return "", err
		}
		if err := x.keepKey(who.Provider, typed); err != nil {
			return "", err
		}
	}
	x.setThinkOn(who.ThinkOn)
	x.use(agent, nil, who.Name, x.choose(who.Model))
	x.tellStatus()
	x.tellSources()
	return "{}", nil
}

// withSavedKey fills in m's saved key when the app sent none, so the app never keeps keys itself.
func (x *Xenon) withSavedKey(m thinking.Model) thinking.Model {
	if m.Key == "" && m.Provider != "" && m.Provider != thinking.Local {
		m.Key, _ = x.host.Secret(keyName(m.Provider))
	}
	return m
}

// keepKey keeps the key the person typed, once its model works.
func (x *Xenon) keepKey(provider, key string) error {
	if key == "" || provider == thinking.Local {
		return nil
	}
	if err := x.host.SetSecret(keyName(provider), key); err != nil {
		return &words.Word{Key: "model.key_save_failed", Args: words.Args{"why": err.Error()}}
	}
	return nil
}

// keyName is the secret a cloud provider's key is kept under; the apps use the same name.
func keyName(provider string) string { return provider }

// choose keeps m as the model chosen last and counts it, so a slow load
// doesn't replace one chosen after it, and returns its number.
func (x *Xenon) choose(m thinking.Model) int {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.chosen++
	x.choice, x.loadErr = m, nil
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
		if chosen == x.chosen {
			x.loaded, x.loadErr = chosen, err
		}
		x.mu.Unlock()
		x.send("model", map[string]string{"error": err.Error()})
		x.tellStatus()
		x.tellSources()
		return
	}
	if x.use(agent, local, m.Name, chosen) {
		x.send("model", map[string]string{})
		x.tellStatus()
		x.tellSources()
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
		x.agent, x.local, x.agentErr, x.loaded = agent, local, nil, chosen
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
	switch {
	case x.agentErr != nil:
		return nil, x.agentErr
	case x.agent == nil:
		return nil, &words.Word{Key: "model.nothing_answers"}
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

// tellStatus tells the app the word it shows for who answers.
func (x *Xenon) tellStatus() {
	var peers []network.Peer
	if node, err := x.node(); err == nil {
		peers, _ = node.Peers(x.ctx)
	}
	x.send("status", x.status(peers))
}

// status is the word the app shows for who answers, given the peers: that
// the model is loading, that nothing answers, or that the device this one
// thinks on is offline, or {} when all is well.
func (x *Xenon) status(peers []network.Peer) words.Word {
	x.mu.Lock()
	thinks, loading, on := x.agent != nil, x.loaded != x.chosen, x.thinkOn
	x.mu.Unlock()
	here := x.deviceName()
	if on == "" || on == here {
		switch {
		case loading:
			return words.Word{Key: "model.loading"}
		case !thinks:
			return words.Word{Key: "model.nothing_answers"}
		}
		return words.Word{}
	}
	online := slices.ContainsFunc(peers, func(p network.Peer) bool { return p.Name == on && p.Online })
	if here != "" && !online { // off the network, it can't tell yet
		return words.Word{Key: "chat.offline", Args: words.Args{"device": on}}
	}
	return words.Word{}
}
