package bind

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/heyxenon/xenon/libxenon/chats"
	"github.com/heyxenon/xenon/libxenon/network"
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

// sendMessage takes {"chat":"…","text":"…","message":"…"} and answers
// with where it went, {"chat":"…","message":"…"}; with no chat, it starts
// one, and with no message, Go names the message. The turn that answers it
// is told as "turn", "step" and "history" events.
func (x *Xenon) sendMessage(args string) (string, error) {
	var in struct{ Chat, Text, Message string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	return reply(x.chats.Send(x.ctx, in.Chat, in.Text, in.Message))
}

// stop takes {"chat":"…"} and stops its turn, on whichever device it
// runs; its queue stays.
func (x *Xenon) stop(args string) (string, error) {
	var in struct{ Chat string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	return "{}", x.chats.Stop(x.ctx, in.Chat)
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

// leave takes the device off the network for good, e.g. {"anyway":true}.
// The chats are the network's, so the device keeps none of them: the peers
// online take what it has first. Unless anyway is set, leave fails while
// messages are being answered here, when no other device is online, or
// when one couldn't take them.
func (x *Xenon) leave(node *network.Node, args string) error {
	var in struct{ Anyway bool }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(x.ctx, time.Minute)
	defer cancel()
	signOut := func() error { return node.SignOut(ctx) }
	if err := x.chats.Leave(ctx, in.Anyway, signOut); err != nil {
		return err
	}
	return x.forget(node)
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
