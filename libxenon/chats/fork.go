package chats

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base32"
	"slices"
	"strings"
	"time"

	"google.golang.org/adk/v2/session"

	"github.com/heyxenon/xenon/libxenon/thinking"
)

// fork settles a chat that this device and peer wrote apart, each while it
// couldn't reach the other: their copies share a start, then go two ways.
// The way whose first event came first keeps the chat; the other becomes a
// chat of its own, the shared start and that way. Every device that finds
// the fork settles it the same way, so the devices agree without asking
// each other.
func (c *Chats) fork(ctx context.Context, net *peers, peer, chat string) error {
	theirs, err := fetchEvents(ctx, net, peer, chat, time.Time{})
	if err != nil {
		return err
	}
	ours, err := c.eventsSince(ctx, chat, time.Time{})
	if err != nil {
		return err
	}
	shared := sharedStart(ours, theirs)
	kept, split := ours[shared:], theirs[shared:]
	if len(kept) == 0 || len(split) == 0 {
		return c.add(ctx, chat, split) // one copy holds the other: no fork after all
	}
	ourWayLost := first(split[0], kept[0])
	if ourWayLost {
		kept, split = split, kept
	}
	mine, err := c.summary(ctx, chat)
	if err != nil {
		return err
	}

	forked := forkID(chat, split[0].ID)
	splitTitle := forkTitle(mine.Title, split[0])
	if err := c.splitOff(ctx, forked, splitTitle, mine.TitledAt, concat(ours[:shared], split)); err != nil {
		return err
	}
	if ourWayLost {
		if err := c.rewrite(ctx, chat, concat(ours[:shared], kept)); err != nil {
			return err
		}
	}
	c.tellList(ctx)
	c.tellPeers(chat)
	c.tellPeers(forked)
	return nil
}

// splitOff makes the chat a fork splits off hold events. This device may
// have it already, from settling the fork before or from a peer that did;
// then it gets those of events that came after its last one, as when the
// way that split off went on here since.
func (c *Chats) splitOff(ctx context.Context, forked, title string, titledAt time.Time, events []*session.Event) error {
	lock := c.chatLock(forked)
	lock.Lock()
	defer lock.Unlock()
	has, err := c.summary(ctx, forked)
	switch {
	case err != nil || has.Deleted:
		return err
	case has.Last == "":
		if err := c.rewrite(ctx, forked, events); err != nil {
			return err
		}
		return c.setTitle(ctx, forked, title, titledAt)
	}
	i := slices.IndexFunc(events, func(e *session.Event) bool { return e.ID == has.Last })
	if i < 0 {
		return c.appendMissing(ctx, forked, events)
	}
	return c.add(ctx, forked, events[i+1:])
}

// appendMissing adds at the end of chat, as new events of its own, those
// of events it doesn't hold: when the chat was written to since it split
// off, they would otherwise sort among its later ones, by time, or be
// lost. Compaction's summaries stay out; they summarize where they were.
func (c *Chats) appendMissing(ctx context.Context, chat string, events []*session.Event) error {
	held, err := c.eventsSince(ctx, chat, time.Time{})
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, e := range held {
		have[e.ID] = true
	}
	last := held[len(held)-1].Timestamp
	var missing []*session.Event
	for _, e := range events {
		copied := hashedID(chat + "/" + e.ID) // the same copy on every device
		if have[e.ID] || have[copied] || e.Actions.Compaction != nil {
			continue
		}
		again := *e
		last = last.Add(time.Microsecond)
		again.ID, again.Timestamp = copied, last
		missing = append(missing, &again)
	}
	return c.add(ctx, chat, missing)
}

// sharedStart counts the events two copies of a chat start with alike.
func sharedStart(a, b []*session.Event) int {
	n := 0
	for n < len(a) && n < len(b) && a[n].ID == b[n].ID {
		n++
	}
	return n
}

// first reports whether a came before b: by time, or by ID when they came
// at the same time.
func first(a, b *session.Event) bool {
	return cmp.Or(a.Timestamp.Compare(b.Timestamp), strings.Compare(a.ID, b.ID)) < 0
}

// forkID names the chat a fork splits off, the same on every device: from
// the chat and the first event of the way that splits off.
func forkID(chat, event string) string {
	return hashedID(chat + "/" + event)
}

// hashedID is an ID made from seed, the same on every device, and looking
// like the random ones.
func hashedID(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:16])
}

// forkTitle titles the chat a fork splits off after the chat, and the
// device that wrote its way.
func forkTitle(title string, e *session.Event) string {
	if device := deviceOf(e); device != "" {
		return title + " (" + device + ")"
	}
	return title + " (copy)"
}

// rewrite makes chat hold events, and nothing else, and gives the app its
// whole history again.
func (c *Chats) rewrite(ctx context.Context, chat string, events []*session.Event) error {
	err := c.events.Delete(ctx, &session.DeleteRequest{AppName: thinking.AppName, UserID: thinking.UserID, SessionID: chat})
	if err != nil {
		return err
	}
	entries, err := c.copyIn(ctx, chat, events)
	c.config.Tell("history", historyNews{Chat: chat, Entries: entries, Whole: true})
	return err
}

func concat(a, b []*session.Event) []*session.Event {
	return append(append([]*session.Event{}, a...), b...)
}
