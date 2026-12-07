package chats

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"time"

	"google.golang.org/adk/v2/session"

	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/network"
)

const (
	// handOffWait bounds how long a device waits to reach the one that runs
	// a chat before it takes the chat on itself. It is well over the time a
	// busy chats.db makes a device wait, so a device that is only slow
	// doesn't look away.
	handOffWait = 10 * time.Second

	// handedOffFor is how long a device takes a chat it handed to a peer as
	// the peer's, while the peer's events of it haven't come: long enough
	// for the peer to catch up and queue the message.
	handedOffFor = handOffWait + network.CallWait
)

// Forwarded is a message a device sends the device that runs its chat.
type Forwarded struct {
	Protocol int    `json:"protocol"`
	Message  Queued `json:"message"`
	CanRun   bool   `json:"canRun"` // the sender has a model and thinks itself, so it can take the chat on
}

// Receipt is how the device that runs a chat takes a forwarded message: it
// queues it, or hands the idle chat to the sender, with its copy of the chat
// to catch up with first, or names the device it handed the chat to already.
type Receipt struct {
	Queued  bool     `json:"queued,omitempty"`
	Yours   bool     `json:"yours,omitempty"`
	Summary *Summary `json:"summary,omitempty"` // with Yours
	Runner  string   `json:"runner,omitempty"`
}

// deliver gets m to the device that runs its chat, so each chat has one
// device answering it at a time.
func (c *Chats) deliver(ctx context.Context, m Queued) error {
	runner, err := c.runnerOrQueue(ctx, m)
	if err != nil || runner == "" {
		return err
	}
	node := c.joined()
	if node == nil {
		return c.takeOnFor(ctx, m, runner) // off the network, no other device can be reached
	}
	c.config.Wake(ctx, runner)
	if c.isOutdated(runner) {
		return &words.Word{Key: "chat.peer_outdated", Args: words.Args{"device": c.labelOf(runner)}}
	}
	f := Forwarded{Protocol: protocol, Message: m, CanRun: c.canRun() && c.answeringPeer() == ""}
	receipt, err := c.forward(ctx, node, runner, f)
	if err == nil && receipt.Runner != "" && receipt.Runner != runner {
		// The runner handed the chat on already: try the one it names, once.
		runner = receipt.Runner
		if runner == c.config.Device() {
			return c.takeOn(ctx, m, runner)
		}
		receipt, err = c.forward(ctx, node, runner, f)
	}
	var refused *network.Refusal
	switch {
	case errors.As(err, &refused):
		return err // the runner is there, and said no
	case err != nil:
		// The runner is away, or so slow it may as well be. Should it have
		// queued m after all, both answer it.
		return c.takeOnFor(ctx, m, runner)
	case receipt.Queued:
		return nil
	case receipt.Yours:
		return c.takeOver(ctx, node, runner, receipt, m)
	}
	return &words.Word{Key: "chat.no_runner"}
}

// takeOver takes on m's chat, which runner handed over: this device first
// catches up with runner's copy, so its turn doesn't answer from a stale
// one.
func (c *Chats) takeOver(ctx context.Context, node *network.Node, runner string, receipt Receipt, m Queued) error {
	couldntCatchUp := &words.Word{Key: "chat.couldnt_catch_up", Args: words.Args{"device": c.labelOf(runner)}}
	if receipt.Summary == nil || receipt.Summary.Chat != m.Chat {
		return couldntCatchUp
	}
	if err := c.catchUp(ctx, node, runner, *receipt.Summary); err != nil {
		return couldntCatchUp
	}
	return c.takeOn(ctx, m, runner)
}

// runnerOrQueue queues m here if this device runs its chat, or would run it
// and thinks itself, and returns "". Otherwise it returns the device to hand
// m to: the one that runs the chat, or the one this device thinks on.
func (c *Chats) runnerOrQueue(ctx context.Context, m Queued) (string, error) {
	c.handing.Lock()
	defer c.handing.Unlock()
	runner, err := c.runnerOf(ctx, m.Chat)
	if err != nil {
		return "", err
	}
	if runner != "" && runner != c.config.Device() {
		return runner, nil
	}
	if on := c.answeringPeer(); on != "" {
		if c.answeringChat(m.Chat) {
			// The turn's end hands it on, should this device have no model by then.
			return "", c.queueHere(ctx, m)
		}
		keep, err := c.waitsForOwnModel(ctx, m.Chat)
		if err != nil {
			return "", err
		}
		if !keep {
			return on, nil
		}
	}
	return "", c.takeOn(ctx, m, runner)
}

// waitsForOwnModel reports whether messages wait here for chat's next turn,
// which this device's model answers. Without a model, they are on their way
// to the answering peer.
func (c *Chats) waitsForOwnModel(ctx context.Context, chat string) (bool, error) {
	if !c.canRun() {
		return false, nil
	}
	return c.busyWith(ctx, chat)
}

// takeOnFor takes m's chat on here because away, the device that would
// answer it, can't be reached. A device that thinks on another doesn't, so
// no other model starts answering by itself.
func (c *Chats) takeOnFor(ctx context.Context, m Queued, away string) error {
	if c.answeringPeer() != "" {
		return &words.Word{Key: "chat.offline", Args: words.Args{"device": c.labelOf(away)}}
	}
	return c.takeOn(ctx, m, away)
}

// takeOn queues m here, so this device runs its chat: it is the chat's
// runner already, or runner handed the chat over or is away. Without a
// model, it says why this device has none.
func (c *Chats) takeOn(ctx context.Context, m Queued, runner string) error {
	if _, err := c.config.Agent(); err != nil {
		if runner == "" || runner == c.config.Device() {
			return err
		}
		return &words.Word{Key: "chat.away_nothing_answers", Args: words.Args{"device": c.labelOf(runner)}}
	}
	return c.queueHere(ctx, m)
}

// canRun reports whether this device has a model to answer with.
func (c *Chats) canRun() bool {
	_, err := c.config.Agent()
	return err == nil
}

// answeringPeer names the peer whose model answers the chats this device
// would answer itself, or "" when this device answers them.
func (c *Chats) answeringPeer() string {
	on := c.config.Answerer()
	if on == c.config.Device() {
		return ""
	}
	return on
}

// handOn delivers the messages waiting here, but for those of the chats in
// skip, to the answering peer when this device has no model to answer them
// with, and unqueues each one delivered.
func (c *Chats) handOn(ctx context.Context, skip map[string]bool) {
	if c.answeringPeer() == "" || c.canRun() {
		return
	}
	var waiting []Queued
	if err := c.db.WithContext(ctx).Order("arrived, id").Find(&waiting).Error; err != nil {
		return
	}
	for _, m := range waiting {
		if !skip[m.Chat] && c.deliver(ctx, m) == nil {
			c.unqueueHere(ctx, m.Chat, m.ID)
		}
	}
}

// forward sends runner a message for the chat it runs.
func (c *Chats) forward(ctx context.Context, node *network.Node, runner string, f Forwarded) (Receipt, error) {
	ctx, cancel := context.WithTimeout(ctx, handOffWait)
	defer cancel()
	var receipt Receipt
	return receipt, node.Call(ctx, runner, "POST", "/chats/"+url.PathEscape(f.Message.Chat)+"/messages", f, &receipt)
}

// receive takes a message a peer forwarded for a chat it thinks this device
// runs, and hands an idle chat to the sender, as the person is using it.
func (c *Chats) receive(ctx context.Context, from string, f Forwarded) (Receipt, error) {
	c.handing.Lock()
	defer c.handing.Unlock()
	chat := f.Message.Chat
	if gone, err := c.deleted(ctx, chat); err != nil || gone {
		return Receipt{}, cmp.Or(err, errDeleted)
	}
	last, _, err := c.lastEvent(ctx, chat)
	if err != nil {
		return Receipt{}, err
	}
	if c.handedTo(chat, last) == from {
		return c.giveTo(ctx, chat, from, last) // a second message, sent before the first was taken on
	}
	runner, err := c.runnerOf(ctx, chat)
	if err != nil {
		return Receipt{}, err
	}
	if runner == from {
		// The device this one thinks runs the chat says this one does: it
		// handed the chat here, and this device hasn't taken it on yet.
		return Receipt{Queued: true}, c.queueSent(ctx, f.Message)
	}
	if runner != "" && runner != c.config.Device() {
		return Receipt{Runner: runner}, nil
	}
	busy, err := c.busyWith(ctx, chat)
	if err != nil {
		return Receipt{}, err
	}
	// A busy chat stays here, and so does one the sender has no model for.
	if busy || !f.CanRun {
		return Receipt{Queued: true}, c.queueSent(ctx, f.Message)
	}
	return c.giveTo(ctx, chat, from, last)
}

// queueSent queues m, which a peer sent, for this device to answer, or
// refuses it when this device has no model.
func (c *Chats) queueSent(ctx context.Context, m Queued) error {
	if !c.canRun() {
		return &words.Word{Key: "chat.nothing_answers_on", Args: words.Args{"device": c.labelOf(c.config.Device())}}
	}
	return c.queueHere(ctx, m)
}

// giveTo hands an idle chat, whose last event is last, to a peer, with
// this device's copy of it.
func (c *Chats) giveTo(ctx context.Context, chat, to, last string) (Receipt, error) {
	s, err := c.summary(ctx, chat)
	if err != nil {
		return Receipt{}, err
	}
	c.mu.Lock()
	c.handed[chat] = handover{to: to, last: last, at: time.Now()}
	c.mu.Unlock()
	return Receipt{Yours: true, Summary: &s}, nil
}

// handover is a chat this device handed to a peer, as it was then.
type handover struct {
	to   string
	last string // the ID of the chat's last event
	at   time.Time
}

// handedTo names the peer this device handed chat to, while nothing has
// happened in the chat since, whose last event is still last, and the
// peer's own news of it may yet come. It is "" otherwise.
func (c *Chats) handedTo(chat, last string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	h, ok := c.handed[chat]
	if !ok {
		return ""
	}
	if h.last != last || time.Since(h.at) > handedOffFor {
		delete(c.handed, chat)
		return ""
	}
	return h.to
}

// runnerOf names the device that runs chat's turns as this device knows, so
// a message goes where they run; it is "" for a chat no one has run.
func (c *Chats) runnerOf(ctx context.Context, chat string) (string, error) {
	if busy, err := c.busyWith(ctx, chat); err != nil || busy {
		return c.config.Device(), err
	}
	last, lastBy, err := c.lastEvent(ctx, chat)
	if err != nil {
		return "", err
	}
	if peer := c.peerRunning(chat); peer != "" {
		return peer, nil
	}
	if to := c.handedTo(chat, last); to != "" {
		return to, nil
	}
	return lastBy, nil
}

// peerRunning names a peer that says it runs a turn of chat or has
// messages queued for it, or "".
func (c *Chats) peerRunning(chat string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for peer, status := range c.statuses[chat] {
		if status.Turn == Running || len(status.Queue) > 0 {
			return peer
		}
	}
	return ""
}

// busyWith reports whether this device runs a turn of chat, or has
// messages queued for it.
func (c *Chats) busyWith(ctx context.Context, chat string) (bool, error) {
	if c.answeringChat(chat) {
		return true, nil
	}
	var queued int64
	err := c.db.WithContext(ctx).Model(&Queued{}).Where("chat = ?", chat).Count(&queued).Error
	return queued > 0, err
}

// lastEvent names chat's last event and the device that stored it, or
// gives "" for both when the chat has none.
func (c *Chats) lastEvent(ctx context.Context, chat string) (id, device string, err error) {
	s, err := c.get(ctx, chat, 1)
	if errors.Is(err, session.ErrNotFound) {
		return "", "", nil
	}
	if err != nil || s.Events().Len() == 0 {
		return "", "", err
	}
	last := s.Events().At(0)
	return last.ID, deviceOf(last), nil
}
