package bind

import (
	"cmp"
	"encoding/json"
	"errors"

	"github.com/heyxenon/xenon/libxenon/chats"
)

// history answers {"chat":"…"} with what the chat holds, e.g.
// [{"id":"…","author":"user","at":"…","device":"mac","parts":[{"text":"hi"}]}].
func (x *Xenon) history(args string) (string, error) {
	var in struct{ Chat string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	return reply(x.chats.History(x.ctx, in.Chat))
}

// queue answers {"chat":"…"} with the messages waiting for the chat's next
// turn, e.g. [{"id":"…","chat":"…","text":"and the kitchen","from":"phone","arrived":"…"}].
func (x *Xenon) queue(args string) (string, error) {
	var in struct{ Chat string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	return reply(x.chats.Queue(x.ctx, in.Chat))
}

// sendMessage takes {"chat":"…","text":"…"} and answers with where it went,
// {"chat":"…","message":"…"}; with no chat, it starts one. The turn that
// answers it is told as "turn", "step" and "history" events.
func (x *Xenon) sendMessage(args string) (string, error) {
	var in struct{ Chat, Text string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	return reply(x.chats.Send(x.ctx, in.Chat, in.Text))
}

// stop takes {"chat":"…"} and stops its turn; its queue stays.
func (x *Xenon) stop(args string) (string, error) {
	var in struct{ Chat string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	x.chats.Stop(in.Chat)
	return "{}", nil
}

// unqueue takes {"chat":"…","message":"…"} off the chat's queue.
func (x *Xenon) unqueue(args string) (string, error) {
	var in struct{ Chat, Message string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	return "{}", x.chats.Unqueue(x.ctx, in.Chat, in.Message)
}

// rename takes {"chat":"…","title":"…"}.
func (x *Xenon) rename(args string) (string, error) {
	var in struct{ Chat, Title string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	return "{}", x.chats.Rename(x.ctx, in.Chat, in.Title)
}

// deleteChat takes {"chat":"…"}.
func (x *Xenon) deleteChat(args string) (string, error) {
	var in struct{ Chat string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	return "{}", x.chats.Delete(x.ctx, in.Chat)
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

// deviceName is this device's name on the network, or "" until it has
// joined: the network may give it a name other than the one it asks for.
func (x *Xenon) deviceName() string {
	node, err := x.node()
	if err != nil {
		return ""
	}
	return node.Name
}
