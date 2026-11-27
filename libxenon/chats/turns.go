package chats

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"slices"

	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/thinking"
)

// turn is the turn this device runs: the chat it answers, the messages it
// answers, and its context, which Stop cancels.
type turn struct {
	id       string
	chat     string
	messages []string // their IDs
	ctx      context.Context
	stop     context.CancelCauseFunc // with thinking.ErrStopped when a person stops it
	stored   *session.Event          // the chat's last event, which its steps come after
	ended    chan struct{}           // closed once it has ended
}

// Run answers the queue one turn at a time from when the chats are Ready
// until ctx ends, passing over a chat whose turn stored none of its
// messages, as with no model, until another message comes, so it doesn't
// hold up the others.
func (c *Chats) Run(ctx context.Context) {
	select {
	case <-c.ready:
	case <-ctx.Done():
		return
	}
	passedOver := map[string]bool{}
	for ctx.Err() == nil {
		t, messages := c.take(ctx, passedOver)
		if t == nil {
			select {
			case <-c.queued:
				clear(passedOver)
			case <-ctx.Done():
			}
			continue
		}
		if !c.answer(ctx, t, messages) {
			passedOver[t.chat] = true
		}
	}
}

// take starts a turn for the chat of the oldest queued message, with every
// message queued for it, oldest first, leaving out the chats in skip. It
// returns nil when nothing waits, or when the device is leaving.
func (c *Chats) take(ctx context.Context, skip map[string]bool) (*turn, []Queued) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.leaving {
		return nil, nil
	}
	query := c.db.WithContext(ctx).Order("arrived, id")
	if len(skip) > 0 {
		query = query.Where("chat NOT IN ?", slices.Collect(maps.Keys(skip)))
	}
	var oldest []Queued
	if err := query.Limit(1).Find(&oldest).Error; err != nil || len(oldest) == 0 {
		return nil, nil
	}
	chat := oldest[0].Chat
	gone, err := c.deleted(ctx, chat)
	if err != nil {
		return nil, nil
	}
	if gone {
		// Answering it would bring a deleted chat back; its messages go too.
		c.db.WithContext(ctx).Delete(&Queued{}, "chat = ?", chat)
		c.ring()
		return nil, nil
	}
	// A chat being caught up with a peer waits until catchUp rings, and
	// holding its lock here means a catch-up that starts later sees the turn.
	lock := c.chatLock(chat)
	if !lock.TryLock() {
		return nil, nil
	}
	defer lock.Unlock()
	var messages []Queued
	if err := c.db.WithContext(ctx).Where("chat = ?", chat).Order("arrived, id").Find(&messages).Error; err != nil {
		return nil, nil
	}
	t := &turn{id: rand.Text(), chat: chat, ended: make(chan struct{})}
	t.ctx, t.stop = context.WithCancelCause(ctx)
	for _, m := range messages {
		t.messages = append(t.messages, m.ID)
	}
	if last, err := c.get(ctx, chat, 1); err == nil && last.Events().Len() > 0 {
		t.stored = last.Events().At(0)
	}
	c.running = t
	return t, messages
}

// answer runs turn t, then takes off the queue the messages its chat holds,
// whether or not the turn went well, and reports whether it took any off.
func (c *Chats) answer(ctx context.Context, t *turn, messages []Queued) bool {
	defer close(t.ended)
	defer t.stop(nil)
	c.tellTurn(t, Running, nil)
	c.tellQueue(ctx, t.chat)

	err := c.runTurn(t, messages)
	if ctx.Err() != nil {
		// The app is closing; the messages stay queued for when it opens.
		c.setRunning(nil)
		return false
	}
	state := Done
	switch {
	case err == thinking.ErrStopped:
		state, err = Stopped, nil // and what it wrote is kept
	case errors.Is(err, thinking.ErrStopped):
		state = Stopped // and err tells why what it wrote wasn't kept
	case err != nil:
		state = Failed
	}
	taken, unqueueErr := c.unqueueStored(ctx, t.chat, messages)
	if err == nil && unqueueErr != nil {
		state, err = Failed, unqueueErr
	}
	c.setRunning(nil)
	c.tellTurn(t, state, err)
	c.tellQueue(ctx, t.chat)
	c.tellList(ctx)
	return taken
}

// runTurn has this device's agent answer messages in turn t, telling the
// app and the peers each step of the reply as it comes.
func (c *Chats) runTurn(t *turn, messages []Queued) error {
	agent, err := c.config.Agent()
	if err != nil {
		return err
	}
	said := make([]thinking.Message, len(messages))
	for i, m := range messages {
		said[i] = thinking.Message{ID: m.ID, Text: m.Text}
	}
	steps := c.relay(t.chat, t.id)
	defer steps.close()
	onParts := func(parts []*genai.Part) {
		// What only the model needs, such as thought signatures, stays out,
		// as in history.
		if parts = written(&genai.Content{Parts: parts}); len(parts) > 0 {
			c.config.Tell("step", step{Chat: t.chat, Parts: parts})
			steps.send(parts)
		}
	}
	return agent.Answer(t.ctx, t.chat, said, onParts)
}

// unqueueStored takes off the queue those of messages that chat holds. It
// reports whether there were any.
func (c *Chats) unqueueStored(ctx context.Context, chat string, messages []Queued) (bool, error) {
	s, err := c.get(ctx, chat, 0)
	if errors.Is(err, session.ErrNotFound) {
		return false, nil // nothing was stored, or the chat was deleted
	}
	if err != nil {
		return false, err
	}
	held := map[string]bool{}
	for e := range s.Events().All() {
		for _, m := range thinking.Said(e) {
			held[m.ID] = true
		}
	}
	var stored []string
	for _, m := range messages {
		if held[m.ID] {
			stored = append(stored, m.ID)
		}
	}
	if len(stored) == 0 {
		return false, nil
	}
	if err := c.db.WithContext(ctx).Delete(&Queued{}, "id IN ?", stored).Error; err != nil {
		return false, err
	}
	return true, nil
}

// Stop stops chat's turn on whichever device runs it, and leaves its queue.
func (c *Chats) Stop(ctx context.Context, chat string) error {
	if c.stopHere(chat) {
		return nil
	}
	net, peer := c.runningOn(chat)
	if peer == "" {
		return nil // no turn of it runs
	}
	return net.call(ctx, peer, "POST", "/chats/"+chat+"/stop", nil, nil)
}

// stopHere stops chat's turn if this device runs it, and reports whether it
// did.
func (c *Chats) stopHere(chat string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running == nil || c.running.chat != chat {
		return false
	}
	c.running.stop(thinking.ErrStopped)
	return true
}

// runningOn names the peer that runs a turn of chat, as the peers last
// told, or "".
func (c *Chats) runningOn(chat string) (*peers, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for peer, status := range c.statuses[chat] {
		if status.Turn == Running {
			return c.net, peer
		}
	}
	return nil, ""
}

// Ready lets Run start answering; call it once this device has caught up
// with the peers online, or found the network out of reach, so a message
// answered elsewhere meanwhile isn't answered twice.
func (c *Chats) Ready() {
	c.readyOnce.Do(func() { close(c.ready) })
}

// AgentChanged has Run try again the chats it passed over, which may have
// waited for a model.
func (c *Chats) AgentChanged() {
	c.ring()
}

func (c *Chats) answeringChat(chat string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running != nil && c.running.chat == chat
}

func (c *Chats) runningAny() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running != nil
}

// stopRunning stops the turn this device runs, if any, and waits for it to
// end, as long as ctx lets it: what it stores as it stops is then here.
func (c *Chats) stopRunning(ctx context.Context) {
	c.mu.Lock()
	t := c.running
	c.mu.Unlock()
	if t == nil {
		return
	}
	t.stop(thinking.ErrStopped)
	select {
	case <-t.ended:
	case <-ctx.Done():
	}
}

func (c *Chats) setRunning(t *turn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.running = t
}

// answering reports whether the running turn answers message. The caller
// holds c.mu.
func (c *Chats) answering(message string) bool {
	return c.running != nil && slices.Contains(c.running.messages, message)
}

// step tells the app a piece of a reply's text or thoughts as it streams.
// The entry the chat stores of the reply comes after its last step; a step
// relayed from a peer that comes later than that is dropped.
type step struct {
	Chat  string        `json:"chat"`
	Parts []*genai.Part `json:"parts"`
}

// TurnState is where a turn is: running, or how it ended.
type TurnState string

const (
	Running TurnState = "running"
	Done    TurnState = "done"
	Stopped TurnState = "stopped" // someone stopped it
	Failed  TurnState = "failed"  // with the error that ended it
	Away    TurnState = "away"    // the device running it went off the network
)

// turnNews tells the app that a turn started or ended, and on which device.
type turnNews struct {
	Chat   string    `json:"chat"`
	Device string    `json:"device"`
	State  TurnState `json:"state"`
	Error  string    `json:"error,omitempty"`
	id     string    // the turn's, which the peers hear in its status
}

// tellTurn tells the app and the peers that this device's turn of chat
// started or ended, and keeps how it is for the peers that ask later.
func (c *Chats) tellTurn(t *turn, state TurnState, err error) {
	news := turnNews{Chat: t.chat, Device: c.config.Device(), State: state, id: t.id}
	if err != nil {
		news.Error = err.Error()
		var said *words.Word
		if errors.As(err, &said) { // such as an account's, inside the model client's error
			news.Error = said.Error()
		}
	}
	c.mu.Lock()
	c.lastTurns[t.chat] = news
	c.mu.Unlock()
	c.config.Tell("turn", news)
	c.tellPeers(t.chat)
}

// lastTurn is how this device's last turn of chat is: running, or how it
// ended. Its state is "" when this device hasn't run one since it opened.
func (c *Chats) lastTurn(chat string) turnNews {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastTurns[chat]
}

// turnOf is the turn of chat the list of chats shows: one running on any
// device, or else this device's last, or else a peer's. It is nil when no
// turn is known since this device opened.
func (c *Chats) turnOf(chat string) *turnNews {
	c.mu.Lock()
	defer c.mu.Unlock()
	var known []turnNews
	if mine, ok := c.lastTurns[chat]; ok {
		known = append(known, mine)
	}
	for peer, status := range c.statuses[chat] {
		if status.Turn != "" {
			known = append(known, turnNews{Chat: chat, Device: peer, State: status.Turn, Error: status.Error})
		}
	}
	if i := slices.IndexFunc(known, func(t turnNews) bool { return t.State == Running }); i >= 0 {
		return &known[i]
	}
	if len(known) > 0 {
		return &known[0]
	}
	return nil
}
