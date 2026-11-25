package chats

import (
	"context"
	"errors"
	"maps"
	"slices"

	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon/libxenon/thinking"
)

// turn is the turn this device runs: the chat it answers, the messages it
// answers, and its context, which Stop cancels.
type turn struct {
	chat     string
	messages []string // their IDs
	ctx      context.Context
	stop     context.CancelCauseFunc // with thinking.ErrStopped when a person stops it
}

// Run answers the queue until ctx ends: one turn at a time, each for the
// chat of the oldest message and every message waiting for it. Messages
// still queued when the app closed are answered when it opens again. A
// chat whose turn stored none of its messages, as when there is no model,
// is passed over until another message comes, so it doesn't hold up the
// others.
func (c *Chats) Run(ctx context.Context) {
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
// returns nil when nothing waits.
func (c *Chats) take(ctx context.Context, skip map[string]bool) (*turn, []Queued) {
	c.mu.Lock()
	defer c.mu.Unlock()
	query := c.db.WithContext(ctx).Order("arrived, id")
	if len(skip) > 0 {
		query = query.Where("chat NOT IN ?", slices.Collect(maps.Keys(skip)))
	}
	var oldest []Queued
	if err := query.Limit(1).Find(&oldest).Error; err != nil || len(oldest) == 0 {
		return nil, nil
	}
	chat := oldest[0].Chat
	var messages []Queued
	if err := c.db.WithContext(ctx).Where("chat = ?", chat).Order("arrived, id").Find(&messages).Error; err != nil {
		return nil, nil
	}
	t := &turn{chat: chat}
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
	defer t.stop(nil)
	c.tellTurn(t.chat, true, nil)
	c.tellQueue(ctx, t.chat)

	err := c.runTurn(t.ctx, t.chat, messages)
	if ctx.Err() != nil {
		// The app is closing; the messages stay queued for when it opens.
		c.setRunning(nil)
		return false
	}
	if err == thinking.ErrStopped {
		err = nil // stopped, keeping what it wrote; any other error is told
	}
	taken, unqueueErr := c.unqueueStored(ctx, t.chat, messages)
	if err == nil {
		err = unqueueErr
	}
	c.setRunning(nil)
	c.tellTurn(t.chat, false, err)
	c.tellQueue(ctx, t.chat)
	c.tellList(ctx)
	return taken
}

// runTurn has this device's agent answer messages in chat, telling the app
// each step of the reply as it comes.
func (c *Chats) runTurn(ctx context.Context, chat string, messages []Queued) error {
	agent, err := c.config.Agent()
	if err != nil {
		return err
	}
	said := make([]thinking.Message, len(messages))
	for i, m := range messages {
		said[i] = thinking.Message{ID: m.ID, Text: m.Text}
	}
	onParts := func(parts []*genai.Part) {
		// What only the model needs, such as thought signatures, stays out,
		// as in history.
		if parts = written(&genai.Content{Parts: parts}); len(parts) > 0 {
			c.config.Tell("step", step{Chat: chat, Parts: parts})
		}
	}
	return agent.Answer(ctx, chat, said, onParts)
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

// Stop stops chat's turn, if this device runs it. Messages waiting for the
// chat's next turn stay.
func (c *Chats) Stop(chat string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running != nil && c.running.chat == chat {
		c.running.stop(thinking.ErrStopped)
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

// step tells the app a piece of a reply as it streams.
type step struct {
	Chat  string        `json:"chat"`
	Parts []*genai.Part `json:"parts"`
}

// turnNews tells the app that a turn started or ended, with why it failed.
type turnNews struct {
	Chat    string `json:"chat"`
	Device  string `json:"device"` // the device that runs it
	Running bool   `json:"running"`
	Error   string `json:"error,omitempty"`
}

func (c *Chats) tellTurn(chat string, running bool, err error) {
	t := turnNews{Chat: chat, Device: c.config.Device(), Running: running}
	if err != nil {
		t.Error = err.Error()
	}
	c.config.Tell("turn", t)
}
