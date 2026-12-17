package chats

import (
	"cmp"
	"context"
	"iter"
	"slices"
	"strings"
	"time"

	"google.golang.org/adk/v2/session"

	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

// deviceKey names, in an event's custom metadata, the device that stored it.
const deviceKey = "device"

// stamped is ADK's session service with each event stamped before it is
// stored: with the device that stores it, and with a time after the chat's
// latest event. It reads a chat's events in turns, as byTurn orders them.
type stamped struct {
	session.Service
	chats *Chats
}

func (s stamped) Get(ctx context.Context, req *session.GetRequest) (*session.GetResponse, error) {
	got, err := s.Service.Get(ctx, req)
	if err != nil {
		return nil, err
	}
	got.Session = byTurn{got.Session}
	return got, nil
}

func (s stamped) AppendEvent(ctx context.Context, chat session.Session, e *session.Event) error {
	if t, ok := chat.(byTurn); ok {
		chat = t.Session // the store takes only its own
	}
	if !thinking.Interrupted(e) { // made alike on every device, from the call it answers
		// In UTC, so every device keeps and tells a time the same way.
		e.Timestamp = after(chat.Events(), e.Timestamp).UTC()
		if e.CustomMetadata == nil {
			e.CustomMetadata = map[string]any{}
		}
		e.CustomMetadata[deviceKey] = s.chats.config.Device()
	}
	if e.Actions.Compaction != nil {
		thinking.SetCovers(e, slices.Collect(chat.Events().All()))
	}
	if err := s.Service.AppendEvent(ctx, chat, e); err != nil {
		return err
	}
	s.chats.afterStore(ctx, chat.ID(), e)
	return nil
}

// after is t, or the first moment after the latest of events if t isn't
// later than it, so the events a device stores in a chat follow each other
// in time. The store keeps times to the microsecond.
func after(events session.Events, t time.Time) time.Time {
	var latest time.Time
	for e := range events.All() {
		if e.Timestamp.After(latest) {
			latest = e.Timestamp
		}
	}
	if t.Truncate(time.Microsecond).After(latest) {
		return t
	}
	return latest.Add(time.Microsecond)
}

// byTurn is a chat with its events in turns: each turn's events together,
// in their time order, and the turns by when each started. ADK orders by
// time alone, which would interleave two turns that ran at once on two
// devices, as when a network cut kept them apart, and part tool calls from
// their results. The order hangs on the events alone, so it is the same on
// every device, however they came. A compaction leaves out the events merged
// in after it was made, which ADK would hide by their time.
type byTurn struct{ session.Session }

func (s byTurn) Events() session.Events {
	events := slices.Collect(s.Session.Events().All())
	for i, e := range events {
		events[i] = thinking.LeaveOutMerged(e, events)
	}
	return inTurns(events)
}

// inTurns orders events by turn: by when the turn started, then by time
// within it. An event with no turn is a turn of its own.
func inTurns(events []*session.Event) eventList {
	started := map[string]time.Time{}
	for _, e := range events {
		turn := turnOf(e)
		if at, ok := started[turn]; !ok || e.Timestamp.Before(at) {
			started[turn] = e.Timestamp
		}
	}
	slices.SortStableFunc(events, func(a, b *session.Event) int {
		return cmp.Or(
			started[turnOf(a)].Compare(started[turnOf(b)]),
			strings.Compare(turnOf(a), turnOf(b)),
			a.Timestamp.Compare(b.Timestamp),
			strings.Compare(a.ID, b.ID),
		)
	})
	return events
}

func turnOf(e *session.Event) string {
	return cmp.Or(e.InvocationID, e.ID)
}

// eventList is events as ADK reads them.
type eventList []*session.Event

func (l eventList) All() iter.Seq[*session.Event] { return slices.Values(l) }
func (l eventList) Len() int                      { return len(l) }
func (l eventList) At(i int) *session.Event       { return l[i] }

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
// of its whole history when events came in out of order.
type historyNews struct {
	Chat    string  `json:"chat"`
	Entries []Entry `json:"entries"`
	Whole   bool    `json:"whole,omitempty"`
}

func deviceOf(e *session.Event) string {
	device, _ := e.CustomMetadata[deviceKey].(string)
	return device
}
