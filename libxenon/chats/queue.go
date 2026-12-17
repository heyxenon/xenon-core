package chats

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm/clause"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

// Queued is a message waiting for its chat's next turn.
type Queued struct {
	ID      string    `json:"id" gorm:"primaryKey"`
	Chat    string    `json:"chat" gorm:"index"`
	Text    string    `json:"text"`
	From    string    `json:"from"`    // the device it was sent from
	Arrived time.Time `json:"arrived"` // when it was queued here, in UTC, which orders the queue
}

func (Queued) TableName() string { return "queue" }

var errDeleted error = &words.Word{Key: "chat.deleted"}

// maxText bounds a message's text: far more than anyone types, and little
// enough that news of a queue of them stays well under what a device takes.
const maxText = 64 << 10

// Sent names the chat a message went to, and the message.
type Sent struct {
	Chat    string `json:"chat"`
	Message string `json:"message"`
}

// Send queues text on the device that runs chat's turns, or here when the
// chat is idle or new (chat ""), keyed by message, or a new ID, so that
// sending it again after an error doesn't get it answered twice.
func (c *Chats) Send(ctx context.Context, chat, text, message string) (Sent, error) {
	if strings.TrimSpace(text) == "" {
		return Sent{}, &words.Word{Key: "chat.nothing_to_send"}
	}
	if len(text) > maxText {
		return Sent{}, &words.Word{Key: "chat.too_long"}
	}
	if message == "" {
		message = rand.Text()
	}
	if chat == "" {
		// Named after its first message, so sending that message again
		// doesn't start a second chat.
		chat = thinking.DerivedID("chat/" + message)
	}
	if gone, err := c.deleted(ctx, chat); err != nil || gone {
		return Sent{}, cmp.Or(err, errDeleted)
	}
	m := Queued{ID: message, Chat: chat, Text: text, From: c.config.Device(), Arrived: time.Now().UTC()}
	if err := c.deliver(ctx, m); err != nil {
		return Sent{}, err
	}
	return Sent{Chat: chat, Message: m.ID}, nil
}

// queueHere queues m for its chat's next turn on this device, unless it is
// queued already, as when a peer sent it again.
func (c *Chats) queueHere(ctx context.Context, m Queued) error {
	m.Arrived = time.Now().UTC()
	if err := c.enqueue(ctx, m); err != nil {
		return err
	}
	c.tellQueue(ctx, m.Chat)
	c.ring()
	return nil
}

// enqueue adds m to the queue, unless it is there already or the device is
// leaving: under the lock that marks it leaving, so no message slips in
// while it hands its chats over.
func (c *Chats) enqueue(ctx context.Context, m Queued) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.leaving {
		return errLeaving
	}
	return c.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&m).Error
}

// ring wakes Run to look at the queue again.
func (c *Chats) ring() {
	select {
	case c.queued <- struct{}{}:
	default: // rung already
	}
}

// Queue lists the messages waiting for chat's next turn, here and on the
// peers online, oldest first.
func (c *Chats) Queue(ctx context.Context, chat string) ([]Queued, error) {
	queue, err := c.localQueue(ctx, chat)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	for _, status := range c.statuses[chat] {
		queue = append(queue, status.Queue...)
	}
	c.mu.Unlock()
	slices.SortFunc(queue, func(a, b Queued) int { return a.Arrived.Compare(b.Arrived) })
	// A device that took a chat on may hold a message the runner holds too.
	seen := map[string]bool{}
	return slices.DeleteFunc(queue, func(m Queued) bool {
		was := seen[m.ID]
		seen[m.ID] = true
		return was
	}), nil
}

// localQueue lists the messages waiting here for chat's next turn, oldest
// first. Those its running turn answers aren't waiting any more.
func (c *Chats) localQueue(ctx context.Context, chat string) ([]Queued, error) {
	var all []Queued
	if err := c.db.WithContext(ctx).Where("chat = ?", chat).Order("arrived, id").Find(&all).Error; err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	waiting := []Queued{}
	for _, m := range all {
		if !c.answering(m.ID) {
			waiting = append(waiting, m)
		}
	}
	return waiting, nil
}

// Unqueue takes a message off chat's queue, on whichever device it waits,
// unless its turn has started.
func (c *Chats) Unqueue(ctx context.Context, chat, message string) error {
	err := c.unqueueHere(ctx, chat, message)
	if !errors.Is(err, errNotWaiting) {
		return err
	}
	peer := c.queuedOn(chat, message)
	if peer == "" {
		c.tellQueue(ctx, chat) // the app showed it waiting, so what it shows is behind
		return err
	}
	return c.joined().Call(ctx, peer, "DELETE", "/chats/"+url.PathEscape(chat)+"/queue/"+url.PathEscape(message), nil, nil)
}

var errNotWaiting error = &words.Word{Key: "chat.not_waiting"}

func (c *Chats) unqueueHere(ctx context.Context, chat, message string) error {
	if err := c.dropQueued(ctx, chat, message); err != nil {
		return err
	}
	c.tellQueue(ctx, chat)
	return nil
}

func (c *Chats) dropQueued(ctx context.Context, chat, message string) error {
	// Held, so no turn takes the message while it goes.
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.answering(message) {
		return &words.Word{Key: "chat.being_answered"}
	}
	removed := c.db.WithContext(ctx).Where("id = ? AND chat = ?", message, chat).Delete(&Queued{})
	if removed.Error != nil {
		return removed.Error
	}
	if removed.RowsAffected == 0 {
		return errNotWaiting
	}
	return nil
}

// queuedOn names the peer where message waits for chat's next turn, as the
// peers last told, or "".
func (c *Chats) queuedOn(chat, message string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for peer, status := range c.statuses[chat] {
		if slices.ContainsFunc(status.Queue, func(m Queued) bool { return m.ID == message }) {
			return peer
		}
	}
	return ""
}

// queueNews tells the app the messages waiting for a chat's next turn.
type queueNews struct {
	Chat  string   `json:"chat"`
	Queue []Queued `json:"queue"`
}

// tellQueue tells the app and the peers that chat's queue changed.
func (c *Chats) tellQueue(ctx context.Context, chat string) {
	if queue, err := c.Queue(ctx, chat); err == nil {
		c.config.Tell("queue", queueNews{Chat: chat, Queue: queue})
	}
	c.tellPeers(chat)
}
