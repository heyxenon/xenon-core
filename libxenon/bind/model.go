package bind

import (
	"encoding/json"
	"slices"

	"github.com/heyxenon/xenon/libxenon/chats"
	"github.com/heyxenon/xenon/libxenon/internal/words"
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
// answered before still does.
func (x *Xenon) useModel(args string) (string, error) {
	var who whoAnswers
	if err := json.Unmarshal([]byte(args), &who); err != nil {
		return "", err
	}
	var agent *thinking.Agent
	if who.Name != "" {
		var err error
		if agent, err = x.newAgent(who.Model); err != nil {
			return "", err
		}
	}
	x.setThinkOn(who.ThinkOn)
	x.use(agent, who.Model)
	x.tellStatus()
	x.tellSources()
	return "{}", nil
}

// startWith answers with the model the app starts with, or keeps why it
// can't, so a bad model setting doesn't stop xenon from starting.
func (x *Xenon) startWith(m thinking.Model) {
	agent, err := x.newAgent(m)
	if err != nil {
		x.mu.Lock()
		x.agentErr, x.model = err, m
		x.mu.Unlock()
		return
	}
	x.use(agent, m)
}

// use puts agent, which answers with m, in place of the one before, and
// tells the other devices the model it answers with.
func (x *Xenon) use(agent *thinking.Agent, m thinking.Model) {
	x.mu.Lock()
	x.agent, x.agentErr, x.model = agent, nil, m
	x.mu.Unlock()
	x.setState(func(s *network.State) { s.Model = m.Name })
	x.chats.AgentChanged()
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
// nothing answers, or that the device this one thinks on is offline, or {}
// when all is well.
func (x *Xenon) status(peers []network.Peer) words.Word {
	x.mu.Lock()
	thinks, on := x.agent != nil, x.thinkOn
	x.mu.Unlock()
	here := x.deviceName()
	if on == "" || on == here {
		if !thinks {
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
