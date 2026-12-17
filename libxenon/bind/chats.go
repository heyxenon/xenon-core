package bind

import (
	"context"
	"encoding/json"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/chats"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// chatCall is the chats call named name, or nil if there's none.
func chatCall(ctx context.Context, name string, c *chats.Chats) func(args string) (string, error) {
	switch name {
	case "chats": // {}; gives the chats, the one updated last first
		return answering(func(struct{}) ([]chats.Chat, error) { return c.List(ctx) })
	case "history": // e.g. {"chat":"…"}; gives [{"id":"…","author":"user","at":"…","device":"mac","parts":[{"text":"hi"}]}]
		return answering(func(a struct{ Chat string }) ([]chats.Entry, error) { return c.History(ctx, a.Chat) })
	case "queue": // e.g. {"chat":"…"}; gives the messages waiting for its next turn, [{"id":"…","chat":"…","text":"and the kitchen","from":"phone","arrived":"…"}]
		return answering(func(a struct{ Chat string }) ([]chats.Queued, error) { return c.Queue(ctx, a.Chat) })
	case "send": // e.g. {"chat":"…","text":"…","message":"…"}, chat "" starting one and message "" letting Go name it; gives {"chat":"…","message":"…"}, then the events "turn", "step" and "history"
		return answering(func(a struct{ Chat, Text, Message string }) (chats.Sent, error) {
			return c.Send(ctx, a.Chat, a.Text, a.Message)
		})
	case "stop": // e.g. {"chat":"…"}; stops its turn on whichever device runs it, and its queue stays
		return with(func(a struct{ Chat string }) error { return c.Stop(ctx, a.Chat) })
	case "unqueue": // e.g. {"chat":"…","message":"…"}
		return with(func(a struct{ Chat, Message string }) error { return c.Unqueue(ctx, a.Chat, a.Message) })
	case "rename": // e.g. {"chat":"…","title":"…"}
		return with(func(a struct{ Chat, Title string }) error { return c.Rename(ctx, a.Chat, a.Title) })
	case "delete": // e.g. {"chat":"…"}
		return with(func(a struct{ Chat string }) error { return c.Delete(ctx, a.Chat) })
	}
	return nil
}

// leave takes the device off the network for good, e.g. {"anyway":true}.
// The chats are the network's, so the device keeps none of them: the peers
// online take what it has first. Unless anyway is set, leave fails while
// messages are being answered here, when no other device is online, or
// when one couldn't take them. Once signed out, the device ends as a
// removed one does: the app hears "removed" and joins again.
func (x *Xenon) leave(node *network.Node, args string) error {
	var in struct{ Anyway bool }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(x.ctx, time.Minute)
	defer cancel()
	signOut := func() error { return node.SignOut(ctx) }
	return x.chats.Leave(ctx, in.Anyway, signOut)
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
