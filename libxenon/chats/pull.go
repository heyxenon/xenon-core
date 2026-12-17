package chats

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"hash"
	"log"
	"maps"
	"net/url"
	"slices"
	"sync"
	"time"

	"google.golang.org/adk/v2/session"

	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

// protocol is the version of how the devices keep the chats in sync. The
// chats of a device on an older one, which split chats it couldn't merge,
// stay apart from this device's until it updates.
const protocol = 2

// Copies is what a device tells of every chat it holds, as a link opens or
// as it leaves the network.
type Copies struct {
	Protocol int       `json:"protocol"`
	Chats    []Summary `json:"chats"`
}

// Summary is what a device tells of its copy of a chat, so another can see
// what its own copy lacks. A chat is the union of the events every device
// wrote to it: two copies hold the same once they hold, for each device,
// as many events up to the same latest one.
type Summary struct {
	Chat     string             `json:"chat"`
	Title    string             `json:"title"`
	TitledAt time.Time          `json:"titledAt"` // zero while its first message titles it
	Deleted  bool               `json:"deleted"`
	Writers  map[string]Written `json:"writers,omitempty"` // by the device that wrote them, "" for one before it joined
	Lease    Lease              `json:"lease"`
}

// Written is what a copy of a chat holds of the events one device wrote.
type Written struct {
	Last   time.Time `json:"last"` // the latest one's time
	Count  int       `json:"count"`
	Digest string    `json:"digest"` // of their IDs, so two copies with as many events but not the same ones differ
}

// differs reports whether a peer's events of a writer, which w summarizes,
// may hold some that this device's, which mine summarizes, lacks: they are
// not the same ones, and the peer's are as many or more. A peer only behind
// is left to catch up with this device instead.
func (w Written) differs(mine Written) bool {
	return w.Digest != mine.Digest && w.Count >= mine.Count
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
		s.Lease = Lease{Holder: rows[0].Holder, Epoch: rows[0].Epoch}
	}
	var events []struct {
		Writer string
		ID     string
		Time   int64 // in microseconds, as the store keeps times
	}
	err := c.db.WithContext(ctx).Raw("SELECT coalesce(json_extract(custom_metadata, '$.device'), '') AS writer, id, timestamp + 0 AS time "+
		"FROM events WHERE app_name = ? AND user_id = ? AND session_id = ? ORDER BY writer, id", thinking.AppName, thinking.UserID, chat).Scan(&events).Error
	if err != nil {
		return Summary{}, err
	}
	digests := map[string]hash.Hash{}
	for _, e := range events {
		if s.Writers == nil {
			s.Writers = map[string]Written{}
		}
		w := s.Writers[e.Writer]
		w.Count++
		if t := time.UnixMicro(e.Time).UTC(); t.After(w.Last) {
			w.Last = t
		}
		s.Writers[e.Writer] = w
		if digests[e.Writer] == nil {
			digests[e.Writer] = sha256.New()
		}
		digests[e.Writer].Write([]byte(e.ID + "\n"))
	}
	for writer, d := range digests {
		w := s.Writers[writer]
		w.Digest = base64.RawURLEncoding.EncodeToString(d.Sum(nil))
		s.Writers[writer] = w
	}
	return s, nil
}

// lacks reports whether this copy may lack events that theirs holds: it
// does when theirs holds a later one, or not the same ones of a writer.
func (s Summary) lacks(theirs Summary) bool {
	for device, t := range theirs.Writers {
		if m := s.Writers[device]; t.Last.After(m.Last) || t.differs(m) {
			return true
		}
	}
	return false
}

// same reports whether two summaries tell of copies alike. Deleted copies
// are alike whatever title each kept, as there is nothing left to take.
func (s Summary) same(other Summary) bool {
	if s.Deleted || other.Deleted {
		return s.Deleted == other.Deleted
	}
	return maps.Equal(s.Writers, other.Writers) && s.Lease == other.Lease && s.Title == other.Title && s.TitledAt.Equal(other.TitledAt)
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
	c.caughtUp(chat, peer)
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
		if err := c.forgetLocked(ctx, theirs.Chat); err != nil {
			return err
		}
		c.tellList(ctx)
		return nil
	}
	if err := c.hearLease(ctx, theirs.Chat, theirs.Lease); err != nil {
		return err
	}
	if err := c.takeTitle(ctx, mine, theirs); err != nil {
		return err
	}
	if !mine.lacks(theirs) {
		return nil
	}
	if c.answeringChat(theirs.Chat) {
		// Its turn would store after events it didn't answer from.
		c.catchUpLater(peer, theirs)
		return errAnswering
	}
	return c.pull(ctx, node, peer, mine, theirs)
}

// pull copies in the events of a chat that peer holds and this device's
// copy, which mine summarizes, lacks: for each device that wrote it, those
// after the latest this device holds, then all of them where the copies
// still hold different ones, as when one was lost to a damaged database.
// Copying in skips what is held, so a pull can always be repeated.
func (c *Chats) pull(ctx context.Context, node *network.Node, peer string, mine, theirs Summary) error {
	for device, t := range theirs.Writers {
		if m := mine.Writers[device]; t.Last.After(m.Last) {
			if err := c.pullWritten(ctx, node, peer, theirs, device, m.Last); err != nil {
				return err
			}
		}
	}
	now, err := c.summary(ctx, theirs.Chat)
	if err != nil {
		return err
	}
	for device, t := range theirs.Writers {
		if t.differs(now.Writers[device]) {
			if err := c.pullWritten(ctx, node, peer, theirs, device, time.Time{}); err != nil {
				return err
			}
		}
	}
	return nil
}

// pullWritten copies in the events of a chat that device wrote after the
// time given, as peer holds them, up to the latest that theirs tells of:
// later ones have steps still on their way over the link, which the app
// must hear first.
func (c *Chats) pullWritten(ctx context.Context, node *network.Node, peer string, theirs Summary, device string, after time.Time) error {
	var events []*session.Event
	query := url.Values{"writer": {device}}
	if !after.IsZero() {
		query.Set("after", after.UTC().Format(time.RFC3339Nano))
	}
	if err := node.Call(ctx, peer, "GET", "/chats/"+url.PathEscape(theirs.Chat)+"/events?"+query.Encode(), nil, &events); err != nil {
		return err
	}
	last := theirs.Writers[device].Last
	events = slices.DeleteFunc(events, func(e *session.Event) bool { return e.Timestamp.After(last) })
	return c.add(ctx, node, peer, theirs.Chat, events)
}

// eventsBy lists the events of chat that device wrote after the time given,
// or all of them when it is zero.
func (c *Chats) eventsBy(ctx context.Context, chat, device string, after time.Time) ([]*session.Event, error) {
	events, err := c.eventsSince(ctx, chat, after)
	return slices.DeleteFunc(events, func(e *session.Event) bool {
		return deviceOf(e) != device || !e.Timestamp.After(after)
	}), err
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

// add copies in those of events, copied from peer as they are, that chat
// doesn't hold yet, and the pictures they show. It tells the app what it
// shows of them, the whole history when one sorts before what the chat
// held, and takes off the queue the messages they answer.
func (c *Chats) add(ctx context.Context, node *network.Node, peer, chat string, events []*session.Event) error {
	held, err := c.eventsSince(ctx, chat, time.Time{})
	if err != nil {
		return err
	}
	has := map[string]bool{}
	var latest time.Time
	for _, e := range held {
		has[e.ID] = true
		if e.Timestamp.After(latest) {
			latest = e.Timestamp
		}
	}
	events = slices.DeleteFunc(events, func(e *session.Event) bool { return has[e.ID] })
	if len(events) == 0 {
		return nil
	}
	slices.SortFunc(events, func(a, b *session.Event) int { return a.Timestamp.Compare(b.Timestamp) })
	entries, err := c.copyIn(ctx, chat, events)
	if dropped, _ := c.dropForkCopies(ctx, chat); dropped || events[0].Timestamp.Before(latest) {
		if all, err := c.History(ctx, chat); err == nil {
			c.config.Tell("history", historyNews{Chat: chat, Entries: all, Whole: true})
		}
	} else if len(entries) > 0 {
		c.config.Tell("history", historyNews{Chat: chat, Entries: entries})
	}
	c.tellList(ctx)
	if err != nil {
		return err
	}
	c.fetchPictures(ctx, node, peer, chat)
	return c.unqueueAnswered(ctx, chat)
}

// dropForkCopies drops from chat the copies an older xenon made of events
// when it split the chat, under IDs made from the chat's and each event's,
// of the events it holds again now, by the union: the model would see each
// tool call twice. A copy of a copy goes too. It reports whether it dropped
// any.
func (c *Chats) dropForkCopies(ctx context.Context, chat string) (bool, error) {
	var ids []string
	err := c.db.WithContext(ctx).Raw("SELECT id FROM events WHERE app_name = ? AND user_id = ? AND session_id = ?",
		thinking.AppName, thinking.UserID, chat).Scan(&ids).Error
	if err != nil {
		return false, err
	}
	held := map[string]bool{}
	for _, id := range ids {
		held[id] = true
	}
	var copies []string
	for _, id := range ids {
		if copied := thinking.DerivedID(chat + "/" + id); held[copied] {
			copies = append(copies, copied)
		}
	}
	if len(copies) == 0 {
		return false, nil
	}
	log.Printf("chats: %s held %d copies of its own events, which go", chat, len(copies))
	err = c.db.WithContext(ctx).Exec("DELETE FROM events WHERE app_name = ? AND user_id = ? AND session_id = ? AND id IN ?",
		thinking.AppName, thinking.UserID, chat, copies).Error
	return err == nil, err
}

// dropAllForkCopies drops the fork copies of every chat, once, as the
// database is brought up to date: later ones come only by the union, which
// add drops.
func (c *Chats) dropAllForkCopies(ctx context.Context) error {
	var chats []string
	if err := c.db.WithContext(ctx).Raw("SELECT DISTINCT session_id FROM events").Scan(&chats).Error; err != nil {
		return err
	}
	for _, chat := range chats {
		if _, err := c.dropForkCopies(ctx, chat); err != nil {
			return err
		}
	}
	return nil
}

// unqueueAnswered takes off chat's queue the messages it holds, as a turn
// on another device answered them.
func (c *Chats) unqueueAnswered(ctx context.Context, chat string) error {
	queue, err := c.localQueue(ctx, chat)
	if err != nil || len(queue) == 0 {
		return err
	}
	taken, err := c.unqueueStored(ctx, chat, queue)
	if taken {
		c.tellQueue(ctx, chat)
	}
	return err
}

// copyIn stores events, copied from a peer as they are, in chat, and
// returns what the app shows of them.
func (c *Chats) copyIn(ctx context.Context, chat string, events []*session.Event) ([]Entry, error) {
	if gone, err := c.deleted(ctx, chat); err != nil || gone {
		return nil, err
	}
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
	// ADK dates the chat by the event stored last, which may be older than others.
	err = c.db.WithContext(ctx).Exec("UPDATE sessions SET update_time = (SELECT max(timestamp) FROM events "+
		"WHERE app_name = ? AND user_id = ? AND session_id = ?) WHERE app_name = ? AND user_id = ? AND id = ?",
		thinking.AppName, thinking.UserID, chat, thinking.AppName, thinking.UserID, chat).Error
	return entries, err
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

// catchUpLater keeps what peer told of a chat this device runs a turn of,
// to catch up with once the turn ends.
func (c *Chats) catchUpLater(peer string, theirs Summary) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.later[theirs.Chat] == nil {
		c.later[theirs.Chat] = map[string]Summary{}
	}
	c.later[theirs.Chat][peer] = theirs
}

// catchUpAfterTurn catches up with what the peers told of chat while this
// device ran a turn of it.
func (c *Chats) catchUpAfterTurn(ctx context.Context, chat string) {
	c.mu.Lock()
	told := c.later[chat]
	delete(c.later, chat)
	node := c.node
	c.mu.Unlock()
	for peer, theirs := range told {
		c.catchUp(ctx, node, peer, theirs)
	}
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
