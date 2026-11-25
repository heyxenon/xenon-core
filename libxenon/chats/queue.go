package chats

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"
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

// Sent names the chat a message went to, and the message.
type Sent struct {
	Chat    string `json:"chat"`
	Message string `json:"message"`
}

// Send queues text for the next turn of chat, or of a new chat when chat
// is "".
func (c *Chats) Send(ctx context.Context, chat, text string) (Sent, error) {
	if strings.TrimSpace(text) == "" {
		return Sent{}, errors.New("there is nothing to send")
	}
	if _, err := c.config.Agent(); err != nil {
		return Sent{}, err
	}
	if chat == "" {
		chat = rand.Text()
	}
	m := Queued{ID: rand.Text(), Chat: chat, Text: text, From: c.config.Device(), Arrived: time.Now().UTC()}
	if err := c.db.WithContext(ctx).Create(&m).Error; err != nil {
		return Sent{}, err
	}
	c.tellQueue(ctx, chat)
	select {
	case c.queued <- struct{}{}:
	default: // rung already
	}
	return Sent{Chat: chat, Message: m.ID}, nil
}

// Queue lists the messages waiting for chat's next turn, oldest first.
// Those its running turn answers aren't waiting any more.
func (c *Chats) Queue(ctx context.Context, chat string) ([]Queued, error) {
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

// Unqueue takes a message off chat's queue, unless its turn has started.
func (c *Chats) Unqueue(ctx context.Context, chat, message string) error {
	if err := c.unqueue(ctx, chat, message); err != nil {
		return err
	}
	c.tellQueue(ctx, chat)
	return nil
}

func (c *Chats) unqueue(ctx context.Context, chat, message string) error {
	// Held, so no turn takes the message while it goes.
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.answering(message) {
		return errors.New("that message is being answered")
	}
	removed := c.db.WithContext(ctx).Where("id = ? AND chat = ?", message, chat).Delete(&Queued{})
	if removed.Error != nil {
		return removed.Error
	}
	if removed.RowsAffected == 0 {
		return errors.New("that message isn't waiting")
	}
	return nil
}

// queueNews tells the app the messages waiting for a chat's next turn.
type queueNews struct {
	Chat  string   `json:"chat"`
	Queue []Queued `json:"queue"`
}

func (c *Chats) tellQueue(ctx context.Context, chat string) {
	if queue, err := c.Queue(ctx, chat); err == nil {
		c.config.Tell("queue", queueNews{Chat: chat, Queue: queue})
	}
}
