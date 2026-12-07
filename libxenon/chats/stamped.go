package chats

import (
	"context"
	"time"

	"google.golang.org/adk/v2/session"

	"github.com/heyxenon/xenon/libxenon/thinking"
)

// deviceKey names, in an event's custom metadata, the device that stored it.
const deviceKey = "device"

// stamped is ADK's session service with each event stamped before it is
// stored: with the device that stores it, and with a time after the chat's
// last event. ADK orders a chat's events by time, and a chat's events come
// from devices whose clocks never quite agree.
type stamped struct {
	session.Service
	chats *Chats
}

func (s stamped) AppendEvent(ctx context.Context, chat session.Session, e *session.Event) error {
	if !thinking.Interrupted(e) { // made alike on every device, from the call it answers
		// In UTC, so every device keeps and tells a time the same way.
		e.Timestamp = after(chat.Events(), e.Timestamp).UTC()
		if e.CustomMetadata == nil {
			e.CustomMetadata = map[string]any{}
		}
		e.CustomMetadata[deviceKey] = s.chats.config.Device()
	}
	if err := s.Service.AppendEvent(ctx, chat, e); err != nil {
		return err
	}
	s.chats.afterStore(ctx, chat.ID(), e)
	return nil
}

// after is t, or the first moment after the last of events if t isn't later
// than it. The store keeps times to the microsecond.
func after(events session.Events, t time.Time) time.Time {
	if events.Len() == 0 {
		return t
	}
	last := events.At(events.Len() - 1).Timestamp
	if t.Truncate(time.Microsecond).After(last) {
		return t
	}
	return last.Add(time.Microsecond)
}

// afterStore doesn't fail the turn when a title isn't kept: the chat's next
// message titles it.
func (c *Chats) afterStore(ctx context.Context, chat string, e *session.Event) {
	if said := thinking.Said(e); len(said) > 0 && c.titleByFirstMessage(ctx, chat, said[0].Text) {
		c.tellList(ctx)
	}
	if entry, ok := shown(e); ok {
		c.config.Tell("history", historyNews{Chat: chat, Entries: []Entry{entry}})
	}
	c.tellPeers(chat)
}

// historyNews tells the app of entries just added to a chat's history, or
// of its whole history when the chat was rewritten.
type historyNews struct {
	Chat    string  `json:"chat"`
	Entries []Entry `json:"entries"`
	Whole   bool    `json:"whole,omitempty"`
}

func deviceOf(e *session.Event) string {
	device, _ := e.CustomMetadata[deviceKey].(string)
	return device
}
