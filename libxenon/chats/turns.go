package chats

import (
	"context"
	"errors"
	"log"
	"net/url"
	"slices"

	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

// turn is the turn this device runs: the chat it answers, the messages it
// answers, and its context, which Stop cancels.
type turn struct {
	chat     string
	messages []string // their IDs
	ctx      context.Context
	stop     context.CancelCauseFunc // with thinking.ErrStopped when a person stops it
	ended    chan struct{}           // closed once it has ended
}

// Run answers the queue one turn at a time from when the chats are Ready
// until ctx ends, passing over a chat whose turn stored none of its
// messages, as with no model, until another message comes, so it doesn't
// hold up the others. With no model but an answering peer, it hands the
// queue to that peer.
func (c *Chats) Run(ctx context.Context) {
	select {
	case <-c.ready:
	case <-ctx.Done():
		return
	}
	passedOver := map[string]bool{}
	for ctx.Err() == nil {
		c.handOn(ctx, passedOver)
		var t *turn
		var messages []Queued
		// Caught up before its turn starts, a chat takes in what peers wrote,
		// or that it was deleted, and which device holds it now.
		if chat := c.next(ctx, passedOver); chat != "" && c.mayRun(ctx, chat) {
			t, messages = c.take(ctx, chat)
		}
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

// next names the chat of the oldest message queued here that this device
// may answer, leaving out the chats in skip, or "" when there is none.
func (c *Chats) next(ctx context.Context, skip map[string]bool) string {
	var chats []string
	if err := c.db.WithContext(ctx).Model(&Queued{}).Group("chat").Order("min(arrived)").Pluck("chat", &chats).Error; err != nil {
		return ""
	}
	for _, chat := range chats {
		// A chat another device holds isn't answered here; handOn sends its messages there.
		if !skip[chat] && !c.waitsForArrival(chat) && !c.heldElsewhere(ctx, chat) {
			return chat
		}
	}
	return ""
}

// take starts a turn of chat with every message queued for it, oldest
// first. It returns nil when the turn can't start now: the device is
// leaving, the chat is being caught up with a peer or is held elsewhere
// since, or nothing waits for it any more.
func (c *Chats) take(ctx context.Context, chat string) (*turn, []Queued) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.leaving || c.heldElsewhere(ctx, chat) {
		return nil, nil
	}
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
	if err := c.db.WithContext(ctx).Where("chat = ?", chat).Order("arrived, id").Find(&messages).Error; err != nil || len(messages) == 0 {
		return nil, nil
	}
	t := &turn{chat: chat, ended: make(chan struct{})}
	t.ctx, t.stop = context.WithCancelCause(ctx)
	for _, m := range messages {
		t.messages = append(t.messages, m.ID)
	}
	c.running = t
	return t, messages
}

// answer runs turn t, then takes off the queue the messages its chat holds,
// whether or not the turn went well, and reports whether it took any off.
func (c *Chats) answer(ctx context.Context, t *turn, messages []Queued) bool {
	ended := func() {
		t.stop(nil)
		close(t.ended)
	}
	c.tellTurn(t, Running, nil)
	c.tellQueue(ctx, t.chat)

	err := c.runTurn(t, messages)
	if ctx.Err() != nil {
		// The app is closing; the messages stay queued for when it opens.
		c.setRunning(nil)
		ended()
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
	ended() // before catching up, which waits for the chat's lock a delete may hold
	c.catchUpAfterTurn(ctx, t.chat)
	return taken
}

// mayRun catches this device's copy of chat up with each peer's, which may
// have a newer lease, as when this device was asleep, and reports whether
// it holds the chat then. A chat no device holds yet it takes.
func (c *Chats) mayRun(ctx context.Context, chat string) bool {
	if node := c.joined(); node != nil {
		for _, peer := range node.Linked() {
			asking, cancel := context.WithTimeout(ctx, forwardWait)
			var theirs Summary
			if node.Call(asking, peer, "GET", "/chats/"+url.PathEscape(chat)+"/summary", nil, &theirs) == nil {
				c.catchUp(asking, node, peer, theirs)
			}
			cancel()
		}
	}
	switch c.holder(ctx, chat) {
	case c.config.Device():
	case "":
	default:
		return false
	}
	if err := c.claim(ctx, chat); err != nil {
		log.Printf("chats: couldn't take the lease of %s: %v", chat, err)
	}
	return true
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
		if m.From != c.config.Device() {
			said[i].On = m.From
		}
	}
	onParts := func(parts []*genai.Part) {
		// What only the model needs, such as thought signatures, stays out,
		// as in history.
		if parts = written(&genai.Content{Parts: parts}); len(parts) > 0 {
			s := step{Chat: t.chat, Parts: parts}
			c.config.Tell("step", s)
			c.sendAll("step", s)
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
	peer := c.runningOn(chat)
	if peer == "" {
		return nil // no turn of it runs
	}
	return c.joined().Call(ctx, peer, "POST", "/chats/"+url.PathEscape(chat)+"/stop", nil, nil)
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
func (c *Chats) runningOn(chat string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for peer, status := range c.statuses[chat] {
		if status.Turn == Running {
			return peer
		}
	}
	return ""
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

// stopAndWait stops the turn this device runs of chat, or of any chat when
// chat is "", and waits for it to end, as long as ctx lets it: what it
// stores as it stops is then here.
func (c *Chats) stopAndWait(ctx context.Context, chat string) {
	c.mu.Lock()
	t := c.running
	c.mu.Unlock()
	if t == nil || chat != "" && t.chat != chat {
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
// The entry the chat stores of the reply comes after its last step.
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
}

// errWentWrong stands in for an error the person can do nothing with,
// which only the log details.
var errWentWrong = &words.Word{Key: "chat.went_wrong"}

// tellTurn tells the app and the peers that this device's turn of chat
// started or ended, and keeps how it is for the peers that ask later.
func (c *Chats) tellTurn(t *turn, state TurnState, err error) {
	news := turnNews{Chat: t.chat, Device: c.config.Device(), State: state}
	if err != nil {
		var said *words.Word
		if !errors.As(err, &said) { // a Word may be inside the model client's error, such as an account's
			log.Printf("chats: a turn of %s failed: %v", t.chat, err)
			said = errWentWrong
		}
		news.Error = said.Error()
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
