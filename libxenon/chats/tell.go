package chats

import (
	"context"
	"slices"
	"time"

	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

// News is what a device tells the others when one of its chats changes:
// its copy of the chat, and what it runs of it.
type News struct {
	Summary Summary `json:"summary"`
	Status  Status  `json:"status"`
}

// Status is what a device runs of a chat: how its last turn of it is,
// running or ended, and the messages waiting there for the next.
type Status struct {
	Turn   TurnState `json:"turn"`   // "" when it ran none since it opened
	TurnID string    `json:"turnId"` // that turn's
	Error  string    `json:"error,omitempty"`
	Queue  []Queued  `json:"queue"`
}

// tellPeers tells each peer online that chat changed. Changes that come
// while news of the chat is on its way to a peer go to it together once
// that news has arrived, so a turn storing event after event doesn't flood
// the peers, and a slow peer holds up no one but itself.
func (c *Chats) tellPeers(chat string) {
	peers, online := c.onlinePeers()
	for _, peer := range online {
		c.tellPeer(peers, peer, chat)
	}
}

func (c *Chats) tellPeer(peers *peers, peer, chat string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	to := peer + " " + chat
	if c.telling[to] {
		c.retell[to] = true
		return
	}
	c.telling[to] = true
	go c.sendNews(peers, peer, chat)
}

// sendNews sends peer news of chat until no change is left untold.
func (c *Chats) sendNews(peers *peers, peer, chat string) {
	to := peer + " " + chat
	for {
		if news, err := c.news(peers.life, chat); err == nil {
			peers.node.Call(peers.life, peer, "POST", "/chats/"+chat+"/news", news, nil)
		}
		c.mu.Lock()
		again := c.retell[to]
		delete(c.retell, to)
		if !again {
			delete(c.telling, to)
		}
		c.mu.Unlock()
		if !again {
			return
		}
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
	status := Status{Turn: last.State, TurnID: last.id, Error: last.Error, Queue: queue}
	return News{Summary: s, Status: status}, nil
}

// hear takes news a peer sent: this device catches up with the peer's copy
// of the chat, and the app hears what the peer runs of it.
func (c *Chats) hear(ctx context.Context, peer string, news News) error {
	peers, _ := c.onlinePeers()
	if peers == nil {
		return nil
	}
	err := c.catchUp(ctx, peers.node, peer, news.Summary)
	c.setStatus(ctx, news.Summary.Chat, peer, news.Status)
	return err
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

// relay passes the steps of a turn to the peers online, each in order, so
// they can show the reply as it streams. Steps a slow peer can't keep up
// with are dropped; it gets the whole reply once the chat stores it.
type relay struct {
	chats *Chats
	turn  string                      // the turn's ID
	peers map[string]chan relayedStep // the steps on their way to each peer
}

// relayedStep is a step a device passes the others, of its turn named
// Turn. It comes after the chat's event named After, the last the turn had
// stored, so a peer that holds later events of the chat holds the step's
// reply already.
type relayedStep struct {
	Parts   []*genai.Part `json:"parts"`
	Turn    string        `json:"turn"`
	After   string        `json:"after"`
	AfterAt time.Time     `json:"afterAt"`
}

// relay starts passing on the steps of chat's turn to the peers online.
func (c *Chats) relay(chat, turn string) *relay {
	peers, online := c.onlinePeers()
	r := &relay{chats: c, turn: turn, peers: map[string]chan relayedStep{}}
	for _, peer := range online {
		steps := make(chan relayedStep, 64)
		r.peers[peer] = steps
		go passSteps(peers, peer, chat, steps)
	}
	return r
}

func (r *relay) send(parts []*genai.Part) {
	s := relayedStep{Parts: parts, Turn: r.turn}
	if last := r.chats.lastStored(); last != nil {
		s.After, s.AfterAt = last.ID, last.Timestamp
	}
	for _, steps := range r.peers {
		select {
		case steps <- s:
		default: // the peer is behind; drop it
		}
	}
}

func (r *relay) close() {
	for _, steps := range r.peers {
		close(steps)
	}
}

// passSteps sends peer the steps of chat's turn as they come.
func passSteps(peers *peers, peer, chat string, steps <-chan relayedStep) {
	for s := range steps {
		peers.node.Call(peers.life, peer, "POST", "/chats/"+chat+"/step", s, nil)
	}
}

// noteStored keeps e as the last event the running turn stored, if it is
// of the turn's chat.
func (c *Chats) noteStored(chat string, e *session.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running != nil && c.running.chat == chat {
		c.running.stored = e
	}
}

// lastStored is the last event the running turn stored, or nil.
func (c *Chats) lastStored() *session.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running == nil {
		return nil
	}
	return c.running.stored
}

// takeStep tells the app a step peer relayed of its turn of chat, unless it
// comes too late. It holds the chat's lock, so a catch-up can't copy in the
// step's reply between the check and the telling.
func (c *Chats) takeStep(ctx context.Context, chat, peer string, s relayedStep) {
	lock := c.chatLock(chat)
	lock.Lock()
	defer func() {
		lock.Unlock()
		c.ring() // a turn of the chat may be waiting for this
	}()
	if c.ended(chat, peer, s.Turn) || c.late(ctx, chat, s) {
		return
	}
	c.config.Tell("step", step{Chat: chat, Parts: s.Parts})
}

// ended reports whether peer said its turn of chat named turn has ended,
// as when it was stopped: the app holds what it stored, and no more steps
// of it come.
func (c *Chats) ended(chat, peer, turn string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	status, ok := c.statuses[chat][peer]
	return ok && status.TurnID == turn && status.Turn != Running
}

// late reports whether a step relayed for chat comes too late: this device
// holds the event it comes after and more since, so the app has the stored
// reply of the step already.
func (c *Chats) late(ctx context.Context, chat string, s relayedStep) bool {
	if s.After == "" {
		return false
	}
	events, err := c.eventsSince(ctx, chat, s.AfterAt)
	if err != nil {
		return false
	}
	i := slices.IndexFunc(events, func(e *session.Event) bool { return e.ID == s.After })
	return i >= 0 && i < len(events)-1
}
