package chats

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"sync"
	"time"

	"google.golang.org/adk/v2/session"

	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/thinking"
)

// Summary is what a device tells of its copy of a chat, so another can see
// what its own copy lacks.
type Summary struct {
	Chat     string    `json:"chat"`
	Title    string    `json:"title"`
	TitledAt time.Time `json:"titledAt"` // zero while its first message titles it
	Deleted  bool      `json:"deleted"`
	Last     string    `json:"last"` // the ID of its last event, or "" when it has none
	LastAt   time.Time `json:"lastAt"`
}

// summaries summarizes this device's copy of every chat, the deleted ones
// too.
func (c *Chats) summaries(ctx context.Context) ([]Summary, error) {
	var rows []chatRow
	if err := c.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	listed, err := c.events.List(ctx, &session.ListRequest{AppName: thinking.AppName, UserID: thinking.UserID})
	if err != nil {
		return nil, err
	}
	chats := map[string]bool{}
	for _, row := range rows {
		chats[row.ID] = true
	}
	for _, s := range listed.Sessions {
		chats[s.ID()] = true
	}
	var all []Summary
	for chat := range chats {
		s, err := c.summary(ctx, chat)
		if err != nil {
			return nil, err
		}
		all = append(all, s)
	}
	return all, nil
}

func (c *Chats) summary(ctx context.Context, chat string) (Summary, error) {
	var rows []chatRow
	if err := c.db.WithContext(ctx).Where("id = ?", chat).Limit(1).Find(&rows).Error; err != nil {
		return Summary{}, err
	}
	s := Summary{Chat: chat}
	if len(rows) > 0 {
		s.Title, s.TitledAt, s.Deleted = rows[0].Title, rows[0].TitledAt, rows[0].Deleted
	}
	last, err := c.get(ctx, chat, 1)
	if errors.Is(err, session.ErrNotFound) {
		return s, nil
	}
	if err != nil {
		return Summary{}, err
	}
	if events := last.Events(); events.Len() > 0 {
		s.Last, s.LastAt = events.At(0).ID, events.At(0).Timestamp
	}
	return s, nil
}

// catchUpAll brings this device's copy of every chat up to date with
// peer's, which theirs summarizes.
func (c *Chats) catchUpAll(ctx context.Context, node *network.Node, peer string, theirs []Summary) error {
	var errs []error
	for _, s := range theirs {
		errs = append(errs, c.catchUp(ctx, node, peer, s))
	}
	return errors.Join(errs...)
}

// catchUp brings this device's copy of a chat up to date with peer's, which
// theirs summarizes, so every device holds the same chat.
func (c *Chats) catchUp(ctx context.Context, node *network.Node, peer string, theirs Summary) error {
	chat := theirs.Chat
	lock := c.chatLock(chat)
	lock.Lock()
	defer func() {
		lock.Unlock()
		c.ring() // a turn of the chat may be waiting for this
	}()
	mine, err := c.summary(ctx, chat)
	if err != nil {
		return err
	}
	if err := c.takeChange(ctx, node, peer, mine, theirs); err != nil {
		return err
	}
	if c.answeringChat(chat) {
		return nil // its turn tells the peers once it ends
	}
	if now, err := c.summary(ctx, chat); err == nil && !now.same(theirs) {
		c.tellPeers(chat)
	}
	return nil
}

// takeChange takes into this device's copy of a chat, which mine
// summarizes, what changed in peer's, which theirs summarizes.
func (c *Chats) takeChange(ctx context.Context, node *network.Node, peer string, mine, theirs Summary) error {
	switch {
	case mine.Deleted:
		return nil
	case theirs.Deleted:
		if err := c.forget(ctx, theirs.Chat); err != nil {
			return err
		}
		c.tellList(ctx)
		return nil
	}
	if err := c.takeTitle(ctx, mine, theirs); err != nil {
		return err
	}
	if theirs.Last == "" || theirs.Last == mine.Last {
		return nil
	}
	if held, err := c.holds(ctx, theirs.Chat, theirs.Last, theirs.LastAt); err != nil || held {
		return err // the peer is behind this device
	}
	if c.answeringChat(theirs.Chat) {
		return errAnswering // its turn would store after events it didn't answer from
	}
	return c.pullEvents(ctx, node, peer, mine, theirs)
}

// same reports whether two summaries tell of copies alike. Deleted copies
// are alike whatever title each kept, as there is nothing left to take.
func (s Summary) same(other Summary) bool {
	if s.Deleted || other.Deleted {
		return s.Deleted == other.Deleted
	}
	return s.Last == other.Last && s.Title == other.Title && s.TitledAt.Equal(other.TitledAt)
}

// chatLock is the lock held while chat is caught up with a peer. A turn of
// the chat doesn't start while it is held.
func (c *Chats) chatLock(chat string) *sync.Mutex {
	lock, _ := c.chatLocks.LoadOrStore(chat, &sync.Mutex{})
	return lock.(*sync.Mutex)
}

// takeTitle takes the peer's title of a chat if it was given later than
// this device's, or if this device has none.
func (c *Chats) takeTitle(ctx context.Context, mine, theirs Summary) error {
	if !theirs.TitledAt.After(mine.TitledAt) && (mine.Title != "" || theirs.Title == "") {
		return nil
	}
	if err := c.setTitle(ctx, theirs.Chat, theirs.Title, theirs.TitledAt); err != nil {
		return err
	}
	c.tellList(ctx)
	return nil
}

// holds reports whether this device's copy of chat holds the event with
// the ID and time given.
func (c *Chats) holds(ctx context.Context, chat, event string, at time.Time) (bool, error) {
	events, err := c.eventsSince(ctx, chat, at)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(events, func(e *session.Event) bool { return e.ID == event }), nil
}

// eventsSince lists chat's events from the time given on, or all of them
// when it is zero. A chat this device doesn't have has none.
func (c *Chats) eventsSince(ctx context.Context, chat string, since time.Time) ([]*session.Event, error) {
	got, err := c.events.Get(ctx, &session.GetRequest{AppName: thinking.AppName, UserID: thinking.UserID, SessionID: chat, After: since.UTC()})
	if errors.Is(err, session.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return slices.Collect(got.Session.Events().All()), nil
}

// pullEvents copies in the events of a chat that peer has after this
// device's last one, which mine summarizes. If the peer doesn't have that
// event, the two wrote the chat apart, and fork settles it.
func (c *Chats) pullEvents(ctx context.Context, node *network.Node, peer string, mine, told Summary) error {
	theirs, err := fetchEvents(ctx, node, peer, told, mine.LastAt)
	if err != nil {
		return err
	}
	if mine.Last == "" {
		return c.add(ctx, mine.Chat, theirs) // this device has none of the chat yet
	}
	i := slices.IndexFunc(theirs, func(e *session.Event) bool { return e.ID == mine.Last })
	if i < 0 {
		return c.fork(ctx, node, peer, told)
	}
	return c.add(ctx, mine.Chat, theirs[i+1:])
}

// add adds events copied from a peer at the end of chat, and tells the app
// what it shows of them.
func (c *Chats) add(ctx context.Context, chat string, events []*session.Event) error {
	if len(events) == 0 {
		return nil
	}
	entries, err := c.copyIn(ctx, chat, events)
	if len(entries) > 0 {
		c.config.Tell("history", historyNews{Chat: chat, Entries: entries})
	}
	c.tellList(ctx)
	return err
}

// fetchEvents gets the events of a chat that peer has from the time given
// on, up to the last that told summarizes: later ones have steps still on
// their way over the link, which the app must hear first.
func fetchEvents(ctx context.Context, node *network.Node, peer string, told Summary, since time.Time) ([]*session.Event, error) {
	var events []*session.Event
	path := "/chats/" + url.PathEscape(told.Chat) + "/events?since=" + since.UTC().Format(time.RFC3339Nano)
	if err := node.Call(ctx, peer, "GET", path, nil, &events); err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(events, func(e *session.Event) bool { return e.ID == told.Last }); i >= 0 {
		events = events[:i+1]
	}
	return events, nil
}

// copyIn stores events, copied from a peer as they are, at the end of chat,
// and returns what the app shows of those it stored.
func (c *Chats) copyIn(ctx context.Context, chat string, events []*session.Event) ([]Entry, error) {
	held, err := c.open(ctx, chat)
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for _, e := range events {
		if err := c.events.AppendEvent(ctx, held, e); err != nil {
			return entries, err
		}
		if entry, ok := shown(e); ok {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// open gets chat to add events to, starting it if this device has none of
// it yet.
func (c *Chats) open(ctx context.Context, chat string) (session.Session, error) {
	got, err := c.events.Get(ctx, &session.GetRequest{AppName: thinking.AppName, UserID: thinking.UserID, SessionID: chat, NumRecentEvents: 1})
	if err == nil {
		return got.Session, nil
	}
	if !errors.Is(err, session.ErrNotFound) {
		return nil, err
	}
	made, err := c.events.Create(ctx, &session.CreateRequest{AppName: thinking.AppName, UserID: thinking.UserID, SessionID: chat})
	if err != nil {
		return nil, err
	}
	return made.Session, nil
}
