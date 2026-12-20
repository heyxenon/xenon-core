package bind

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/heyxenon/xenon-core/libxenon/chats"
	"github.com/heyxenon/xenon-core/libxenon/control"
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
	"github.com/heyxenon/xenon-core/libxenon/thinking/lend"
	"github.com/heyxenon/xenon-core/libxenon/thinking/local"
)

// models answers with catwalk's providers, those of the accounts signed in
// here, and the models xenon offers to run on this device.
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
	// []any, as the models offered here carry more than catwalk's providers do.
	list := []any{}
	for _, p := range providers {
		list = append(list, p)
	}
	list = append(list, offeredHere{ID: local.Provider, Models: x.thinking.LocalModels})
	return reply(list, nil)
}

// offeredHere lists the models xenon offers to run on this device as a
// provider, with the size and use catwalk's Model has no room for.
type offeredHere struct {
	ID     string                `json:"id"`
	Name   string                `json:"name"` // "", as the apps read every provider's name
	Models []thinking.LocalModel `json:"models"`
}

// whoAnswers is who answers the chats this device would answer itself: the
// device ThinkOn names, if any, else this device's own model.
type whoAnswers struct {
	thinking.Model
	ThinkOn string `json:"thinkOn"`
}

// setWhoAnswers answers the call "model": from now on this device's chats
// are answered by Who's device, or else its own model, or nothing. A running
// turn keeps its model; a model that can't be used fails the call and
// changes nothing. A model on this device starts at once, and a model
// before it on this device stops.
func (x *Xenon) setWhoAnswers(args string) (string, error) {
	var who whoAnswers
	if err := json.Unmarshal([]byte(args), &who); err != nil {
		return "", err
	}
	if who.Provider == local.Provider {
		return x.chooseLocal(who)
	}
	var agent *thinking.Agent
	if who.Name != "" {
		typed := who.Key
		who.Model = x.withSavedKey(who.Model)
		var err error
		if agent, err = x.newAgent(who.Model); err != nil {
			return "", err
		}
		if err := x.keepKey(who.Provider, typed); err != nil {
			return "", err
		}
		x.rememberModel(who.Model)
	}
	x.usage.Count("thinker_chosen", map[string]any{"place": thinkerPlace(who)})
	x.local.mu.Lock()
	x.stopLocal()
	x.use(who, agent, nil)
	x.local.mu.Unlock()
	x.tellStatus()
	x.tellSources()
	return "{}", nil
}

// withSavedKey fills in m's saved key when the app sent none, so the app never keeps keys itself.
func (x *Xenon) withSavedKey(m thinking.Model) thinking.Model {
	if m.Key == "" && m.Provider != "" {
		m.Key, _ = x.host.Secret(keyName(m.Provider))
	}
	return m
}

// keepKey keeps the key the person typed, once its model works.
func (x *Xenon) keepKey(provider, key string) error {
	if key == "" {
		return nil
	}
	if err := x.host.SetSecret(keyName(provider), key); err != nil {
		return &words.Word{Key: "model.key_save_failed", Args: words.Args{"why": err.Error()}}
	}
	return nil
}

// keyName is the secret a cloud provider's key is kept under; the apps use the same name.
func keyName(provider string) string { return provider }

// startWith answers as the app starts with, or keeps why its model can't,
// so a bad model setting doesn't stop xenon from starting. A model on this
// device stays stopped until the person starts it.
func (x *Xenon) startWith(who whoAnswers) {
	if who.Provider == local.Provider {
		x.use(who, nil, wordStopped)
		return
	}
	var agent *thinking.Agent
	var err error
	if who.Name != "" {
		who.Model = x.withSavedKey(who.Model)
		agent, err = x.newAgent(who.Model)
	}
	x.use(who, agent, err)
}

// use puts who in place of who answered before, with agent for its model or
// agentErr for why there is none, and tells the other devices the model
// this one answers with.
func (x *Xenon) use(who whoAnswers, agent *thinking.Agent, agentErr error) {
	x.mu.Lock()
	x.agent, x.agentErr, x.model, x.answerer = agent, agentErr, who.Model, who.ThinkOn
	x.mu.Unlock()
	answersWith := who.Name
	if agentErr != nil {
		answersWith = ""
	}
	x.setState(func(s *network.State) { s.Model = answersWith })
	x.lendNow()
	x.chats.AgentChanged()
}

// ownAgent is this device's agent, or why it has none.
func (x *Xenon) ownAgent() (chats.Agent, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	switch {
	case x.agentErr != nil:
		return nil, x.agentErr
	case x.agent == nil:
		return nil, &words.Word{Key: "model.nothing_answers"}
	}
	return toolTurn{x.agent, x.toolHolds}, nil
}

// answererName names the device that answers the chats this one would, or "".
func (x *Xenon) answererName() string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.answerer
}

// tellStatus tells the app the word it shows for who answers.
func (x *Xenon) tellStatus() {
	var peers []network.Peer
	if node, err := x.node(); err == nil {
		if peers, err = node.Peers(x.ctx); err != nil {
			return // with no peers, the word would say the answerer is offline
		}
	}
	x.send("status", x.status(peers))
}

// status is the word the app shows for who answers, given the peers: why
// this device's model doesn't answer, that the answerer is offline or has
// no model, or {} when all is well.
func (x *Xenon) status(peers []network.Peer) words.Word {
	x.mu.Lock()
	hasAgent, agentErr, answerer, model := x.agent != nil, x.agentErr, x.answerer, x.model
	x.mu.Unlock()
	here := x.deviceName()
	if answerer == "" || answerer == here {
		var why *words.Word
		lender, borrowed := lend.DeviceOf(model.Provider)
		switch {
		case hasAgent && borrowed && here != "":
			return borrowedStatus(model, lender, x.label(lender), peers)
		case hasAgent:
			return words.Word{}
		case errors.As(agentErr, &why):
			return *why
		}
		return words.Word{Key: "model.nothing_answers"}
	}
	if here == "" {
		return words.Word{} // off the network, it can't tell yet
	}
	i := slices.IndexFunc(peers, func(p network.Peer) bool { return p.Name == answerer })
	shown := x.label(answerer)
	offline := words.Word{Key: "chat.offline", Args: words.Args{"device": shown}}
	switch {
	case i < 0 || !peers[i].Online:
		return offline
	case peers[i].State.Platform == "": // its link closed, as when iOS paused xenon there
		if x.wakeable(answerer, peers) {
			return words.Word{} // a message wakes it
		}
		return offline
	case peers[i].State.Model == "":
		return words.Word{Key: "chat.nothing_answers_on", Args: words.Args{"device": shown}}
	}
	return words.Word{}
}

// wakeable says whether a doorbell, this device's or a peer's, can wake
// xenon on device when a chat needs it.
func (x *Xenon) wakeable(device string, peers []network.Peer) bool {
	node, err := x.node()
	if err != nil {
		return false
	}
	me := network.Peer{Name: node.Name, Online: true, State: node.StateOf(node.Name)}
	return len(control.Doorbells(node.Name, device, append(peers, me))) > 0
}
