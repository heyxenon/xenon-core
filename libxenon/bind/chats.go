package bind

import "encoding/json"

// history answers {"chat":"…"} with what the chat holds, e.g.
// [{"id":"…","author":"user","at":"…","device":"mac","parts":[{"text":"hi"}]}].
func (x *Xenon) history(args string) (string, error) {
	var in struct{ Chat string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	return reply(x.chats.History(x.ctx, in.Chat))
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

// deviceName is this device's name on the network, or "" until it has
// joined: the network may give it a name other than the one it asks for.
func (x *Xenon) deviceName() string {
	node, err := x.node()
	if err != nil {
		return ""
	}
	return node.Name
}
