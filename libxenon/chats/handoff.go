package chats

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"slices"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// A test shortens these.
var (
	// forwardWait bounds asking the device that runs a chat to take a
	// message. It is well over the time a busy chats.db makes a device wait.
	forwardWait = 10 * time.Second

	// linkVerdictWait bounds waiting, after a device couldn't be reached, for
	// its link to say whether it is gone: a link is pinged every 5 seconds,
	// and closes once 10 pass without an answer.
	linkVerdictWait = 20 * time.Second
)

// Forwarded is a message a device sends the device that holds its chat.
type Forwarded struct {
	Protocol int    `json:"protocol"`
	Message  Queued `json:"message"`
	Lease    Lease  `json:"lease"`  // the chat's, as the sender knows it
	CanRun   bool   `json:"canRun"` // the sender has a model, thinks itself and is caught up, so it can take the chat on
}

// Receipt is how the device that holds a chat takes a forwarded message:
// it queues it, or hands the idle chat to the sender, with its copy of the
// chat to catch up with first. Lease is the chat's as it knows it, which
// names another holder when the chat isn't its own any more.
type Receipt struct {
	Queued  bool     `json:"queued,omitempty"`
	Yours   bool     `json:"yours,omitempty"`
	Summary *Summary `json:"summary,omitempty"` // with Yours
	Lease   Lease    `json:"lease"`
}

// deliver gets m to the device that holds its chat, so each chat has one
// device answering it at a time.
func (c *Chats) deliver(ctx context.Context, m Queued) error {
	// Should the chat be handed here, it is busy until its message waits
	// here and it is caught up, so the chat isn't handed on meanwhile.
	c.arrive(m.Chat, 1)
	defer c.arrive(m.Chat, -1)
	runner, err := c.runnerOrQueue(ctx, m)
	if err != nil || runner == "" {
		return err
	}
	if c.isOutdated(runner) {
		return &words.Word{Key: "chat.peer_outdated", Args: words.Args{"device": c.labelOf(runner)}}
	}
	node := c.joined()
	if node == nil {
		return c.takeOnFor(ctx, m, runner) // off the network, no other device can be reached
	}
	c.config.Wake(ctx, runner)
	receipt, err := c.forward(ctx, node, runner, m)
	if err == nil && !receipt.Queued && !receipt.Yours {
		// It handed the chat on already: try the holder it names, once.
		if runner = receipt.Lease.Holder; runner == "" || runner == c.config.Device() {
			return c.takeOn(ctx, m)
		}
		receipt, err = c.forward(ctx, node, runner, m)
	}
	var refused *network.Refusal
	switch {
	case errors.As(err, &refused):
		return err // the holder is there, and said no
	case err != nil && c.stillLinked(ctx, runner):
		// Only slow: taking the chat over now would make two runners.
		return &words.Word{Key: "chat.couldnt_reach", Args: words.Args{"device": c.labelOf(runner)}}
	case err != nil:
		return c.takeOnFor(ctx, m, runner)
	case receipt.Queued:
		return nil
	case receipt.Yours:
		return c.takeOver(ctx, node, runner, receipt, m)
	}
	return &words.Word{Key: "chat.no_runner"}
}

// stillLinked waits for the link to peer to say whether peer is gone, and
// reports whether it is still there.
func (c *Chats) stillLinked(ctx context.Context, peer string) bool {
	ctx, cancel := context.WithTimeout(ctx, linkVerdictWait)
	defer cancel()
	for {
		node := c.joined()
		if node == nil || !slices.Contains(node.Linked(), peer) {
			return false
		}
		select {
		case <-ctx.Done():
			return true
		case <-time.After(time.Second / 2):
		}
	}
}

// takeOver takes on m's chat, which runner handed over in the lease forward
// took: m waits here while this device catches up with runner's copy, so
// its turn doesn't answer from a stale one. Should it fail to, it gives the
// chat back rather than hold it behind, and handOn sends runner what waits
// here for it, m among them, for runner to answer.
func (c *Chats) takeOver(ctx context.Context, node *network.Node, runner string, receipt Receipt, m Queued) error {
	if err := c.waitHere(ctx, m); err != nil {
		return err
	}
	if receipt.Summary != nil && receipt.Summary.Chat == m.Chat && c.catchUp(ctx, node, runner, *receipt.Summary) == nil {
		return nil
	}
	c.handing.Lock()
	defer c.handing.Unlock()
	c.giveBack(m.Chat, runner)
	if err := c.handTo(ctx, m.Chat, runner); err != nil {
		return err
	}
	c.ring()
	return nil
}

// giveBack keeps that this device gave chat back to peer, not caught up
// with it, so it doesn't take the chat on again until it is.
func (c *Chats) giveBack(chat, peer string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gaveBack[chat] = peer
}

// caughtUp forgets that this device gave chat back to peer.
func (c *Chats) caughtUp(chat, peer string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gaveBack[chat] == peer {
		delete(c.gaveBack, chat)
	}
}

func (c *Chats) gaveBackChat(chat string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gaveBack[chat] != ""
}

// waitHere queues m here if this device holds its chat, or delivers it to
// the device that took the chat on since.
func (c *Chats) waitHere(ctx context.Context, m Queued) error {
	c.handing.Lock()
	held := c.holder(ctx, m.Chat) == c.config.Device()
	var err error
	if held {
		err = c.queueSent(ctx, m)
	}
	c.handing.Unlock()
	if held {
		return err
	}
	return c.deliver(ctx, m)
}

// arrive counts a message on its way to chat, which may be handed here.
func (c *Chats) arrive(chat string, by int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.arriving[chat] += by; c.arriving[chat] > 0 {
		return
	}
	delete(c.arriving, chat)
	if c.awaited[chat] {
		delete(c.awaited, chat)
		c.ring() // its turn can start now
	}
}

func (c *Chats) arrivingAt(chat string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.arriving[chat] > 0
}

// waitsForArrival reports whether a message is on its way to chat, and if
// so has arrive ring once none is.
func (c *Chats) waitsForArrival(chat string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.arriving[chat] > 0 {
		c.awaited[chat] = true
	}
	return c.arriving[chat] > 0
}

// runnerOrQueue queues m here if this device holds its chat, or no device
// does, and this device answers it itself, and returns "". Otherwise it
// returns the device to hand m to: the chat's holder, or the one this
// device thinks on.
func (c *Chats) runnerOrQueue(ctx context.Context, m Queued) (string, error) {
	c.handing.Lock()
	defer c.handing.Unlock()
	if c.heldElsewhere(ctx, m.Chat) {
		return c.holder(ctx, m.Chat), nil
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
	return "", c.takeOn(ctx, m)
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

// takeOnFor takes m's chat over because away, which holds it or would
// answer it, can't be reached and its link is down. A device that thinks
// on another doesn't, so no other model starts answering by itself.
func (c *Chats) takeOnFor(ctx context.Context, m Queued, away string) error {
	if c.answeringPeer() != "" {
		return &words.Word{Key: "chat.offline", Args: words.Args{"device": c.labelOf(away)}}
	}
	if _, err := c.config.Agent(); err != nil {
		return &words.Word{Key: "chat.away_nothing_answers", Args: words.Args{"device": c.labelOf(away)}}
	}
	return c.takeOn(ctx, m)
}

// takeOn queues m here, holding its chat from now on. Without a model, it
// says why this device has none.
func (c *Chats) takeOn(ctx context.Context, m Queued) error {
	if _, err := c.config.Agent(); err != nil {
		return err
	}
	if err := c.claim(ctx, m.Chat); err != nil {
		return err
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
// skip, whose chat another device holds now, or all of them when this
// device has no model to answer them with but an answering peer, and
// unqueues each one that went.
func (c *Chats) handOn(ctx context.Context, skip map[string]bool) {
	noModel := c.answeringPeer() != "" && !c.canRun()
	var waiting []Queued
	if err := c.db.WithContext(ctx).Order("arrived, id").Find(&waiting).Error; err != nil {
		return
	}
	for _, m := range waiting {
		if skip[m.Chat] || !noModel && !c.heldElsewhere(ctx, m.Chat) {
			continue
		}
		if c.deliver(ctx, m) == nil && c.heldElsewhere(ctx, m.Chat) {
			c.unqueueHere(ctx, m.Chat, m.ID)
		}
	}
}

// forward asks runner, which holds m's chat, to take m.
func (c *Chats) forward(ctx context.Context, node *network.Node, runner string, m Queued) (Receipt, error) {
	ctx, cancel := context.WithTimeout(ctx, forwardWait)
	defer cancel()
	lease, err := c.lease(ctx, m.Chat)
	if err != nil {
		return Receipt{}, err
	}
	f := Forwarded{Protocol: protocol, Message: m, Lease: lease, CanRun: c.canRun() && c.answeringPeer() == "" && !c.gaveBackChat(m.Chat)}
	var receipt Receipt
	if err := node.Call(ctx, runner, "POST", "/chats/"+url.PathEscape(m.Chat)+"/messages", f, &receipt); err != nil {
		return Receipt{}, err
	}
	return receipt, c.hearLease(ctx, m.Chat, receipt.Lease)
}

// receive takes a message a peer forwarded for a chat it thinks this device
// holds. A chat this device runs, or one the sender has no model for, it
// queues; an idle chat it hands to the sender, as the person is using it.
func (c *Chats) receive(ctx context.Context, from string, f Forwarded) (Receipt, error) {
	c.handing.Lock()
	defer c.handing.Unlock()
	chat := f.Message.Chat
	if gone, err := c.deleted(ctx, chat); err != nil || gone {
		return Receipt{}, cmp.Or(err, errDeleted)
	}
	if err := c.hearLease(ctx, chat, f.Lease); err != nil {
		return Receipt{}, err
	}
	lease, err := c.lease(ctx, chat)
	if err != nil {
		return Receipt{}, err
	}
	if h := c.holder(ctx, chat); h != "" && h != c.config.Device() && h != from {
		return Receipt{Lease: Lease{Holder: h, Epoch: lease.Epoch}}, nil
	}
	busy, err := c.busyWith(ctx, chat)
	if err != nil {
		return Receipt{}, err
	}
	// A message of this device's own may be on its way to the chat just handed here.
	if busy || c.arrivingAt(chat) || !f.CanRun {
		if err := c.queueSent(ctx, f.Message); err != nil {
			return Receipt{}, err
		}
		if err := c.claim(ctx, chat); err != nil {
			return Receipt{}, err
		}
		lease, err := c.lease(ctx, chat)
		return Receipt{Queued: true, Lease: lease}, err
	}
	// The sender may hold it already: its message before this one came just now.
	if err := c.handTo(ctx, chat, from); err != nil {
		return Receipt{}, err
	}
	s, err := c.summary(ctx, chat)
	return Receipt{Yours: true, Summary: &s, Lease: s.Lease}, err
}

// queueSent queues m, which a peer sent, for this device to answer, or
// refuses it when this device has no model.
func (c *Chats) queueSent(ctx context.Context, m Queued) error {
	if !c.canRun() {
		return &words.Word{Key: "chat.nothing_answers_on", Args: words.Args{"device": c.labelOf(c.config.Device())}}
	}
	return c.queueHere(ctx, m)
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
