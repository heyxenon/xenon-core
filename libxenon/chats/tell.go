package chats

import (
	"context"
	"slices"
)

// News is what a device tells the others when one of its chats changes:
// its copy of the chat, and what it runs of it.
type News struct {
	Protocol int     `json:"protocol"`
	Summary  Summary `json:"summary"`
	Status   Status  `json:"status"`
}

// Status is what a device runs of a chat: how its last turn of it is,
// running or ended, and the messages waiting there for the next.
type Status struct {
	Turn  TurnState `json:"turn"` // "" when it ran none since it opened
	Error string    `json:"error,omitempty"`
	Queue []Queued  `json:"queue"`
}

// tellPeers tells each linked peer that chat changed. A link keeps its
// messages in order, so a reply's steps reach a peer before the news of it.
func (c *Chats) tellPeers(chat string) {
	if news, err := c.news(context.Background(), chat); err == nil {
		c.sendAll("chat", news)
	}
}

// sendAll sends v to each linked peer, once this device has joined.
func (c *Chats) sendAll(kind string, v any) {
	if node := c.joined(); node != nil {
		node.SendAll(kind, v)
	}
}

// news is what this device tells the others of chat.
func (c *Chats) news(ctx context.Context, chat string) (News, error) {
	s, err := c.summary(ctx, chat)
	if err != nil {
		return News{}, err
	}
	queue, err := c.localQueue(ctx, chat)
	if err != nil {
		return News{}, err
	}
	last := c.lastTurn(chat)
	status := Status{Turn: last.State, Error: last.Error, Queue: queue}
	return News{Protocol: protocol, Summary: s, Status: status}, nil
}

// hear takes news a peer sent: this device catches up with the peer's copy
// of the chat, and the app hears what the peer runs of it.
func (c *Chats) hear(ctx context.Context, peer string, news News) {
	if c.outdatedPeer(peer, news.Protocol) {
		return
	}
	c.catchUp(ctx, c.joined(), peer, news.Summary)
	c.setStatus(ctx, news.Summary.Chat, peer, news.Status)
}

// setStatus keeps what peer runs of chat, and tells the app what changed.
func (c *Chats) setStatus(ctx context.Context, chat, peer string, status Status) {
	c.mu.Lock()
	was := c.statuses[chat][peer]
	if c.statuses[chat] == nil {
		c.statuses[chat] = map[string]Status{}
	}
	c.statuses[chat][peer] = status
	c.mu.Unlock()
	c.tellChange(ctx, chat, peer, was, status)
}

// forgetStatuses forgets what a peer that went away said it runs, and the
// chats this device handed it, and tells the app. A turn it was running is
// away, until the peer tells of it again.
func (c *Chats) forgetStatuses(peer string) {
	c.mu.Lock()
	gone := map[string]Status{}
	for chat, of := range c.statuses {
		if was, ok := of[peer]; ok {
			gone[chat] = was
			of[peer] = Status{Turn: awayIfRunning(was.Turn)}
		}
	}
	for chat, handed := range c.handed {
		if handed.to == peer {
			delete(c.handed, chat)
		}
	}
	c.mu.Unlock()
	for chat, was := range gone {
		c.tellChange(context.Background(), chat, peer, was, Status{Turn: awayIfRunning(was.Turn)})
	}
}

func awayIfRunning(turn TurnState) TurnState {
	if turn == Running {
		return Away
	}
	return turn
}

// tellChange tells the app what changed of what peer runs of chat. A peer
// back from away that tells of no turn has lost the one it was running.
func (c *Chats) tellChange(ctx context.Context, chat, peer string, was, now Status) {
	turn := now.Turn
	if was.Turn == Away && turn == "" {
		turn = Stopped
	}
	if turn != "" && turn != was.Turn {
		c.config.Tell("turn", turnNews{Chat: chat, Device: peer, State: turn, Error: now.Error})
	}
	if !slices.EqualFunc(was.Queue, now.Queue, func(a, b Queued) bool { return a.ID == b.ID }) {
		if queue, err := c.Queue(ctx, chat); err == nil {
			c.config.Tell("queue", queueNews{Chat: chat, Queue: queue})
		}
	}
}
