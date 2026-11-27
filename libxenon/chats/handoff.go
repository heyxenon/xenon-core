package chats

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"google.golang.org/adk/v2/session"

	"github.com/heyxenon/xenon/libxenon/internal/words"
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
	handedOffFor = handOffWait + peerWait
)

// Handoff is a message a device sends the device that runs its chat.
type Handoff struct {
	Message Queued `json:"message"`
	CanRun  bool   `json:"canRun"` // the sender has a model and thinks itself, so it can take the chat on
}

// HandedOff is how the device that runs a chat takes a message: it queues
// it, or hands the idle chat to the sender, with its copy of the chat to
// catch up with first, or names the device it handed the chat to already.
type HandedOff struct {
	Queued  bool     `json:"queued,omitempty"`
	Yours   bool     `json:"yours,omitempty"`
	Summary *Summary `json:"summary,omitempty"` // with Yours
	Runner  string   `json:"runner,omitempty"`
}

// deliver gets m to the device that runs its chat, or to the device this
// one thinks on when it would run the chat itself. When that device can't
// be reached, this one takes the chat on, from what the other last told it,
// unless it thinks on another device: then sending fails.
func (c *Chats) deliver(ctx context.Context, m Queued) error {
	runner, err := c.runnerOrQueue(ctx, m)
	if err != nil || runner == "" {
		return err
	}
	net, _ := c.onlinePeers()
	if net == nil {
		return c.takeOnFor(ctx, m, runner) // off the network, no other device can be reached
	}
	h := Handoff{Message: m, CanRun: c.canRun() && c.thinkOn() == ""}
	answer, err := c.handTo(ctx, net, runner, h)
	if err == nil && answer.Runner != "" && answer.Runner != runner {
		// The runner handed the chat on already: try the one it names, once.
		runner = answer.Runner
		if runner == c.config.Device() {
			return c.takeOn(ctx, m, runner)
		}
		answer, err = c.handTo(ctx, net, runner, h)
	}
	var refused *refusal
	switch {
	case errors.As(err, &refused):
		return err // the runner is there, and said no
	case err != nil:
		// The runner is away, or so slow it may as well be. Should it have
		// queued m after all, both answer it, and the chat forks.
		return c.takeOnFor(ctx, m, runner)
	case answer.Queued:
		return nil
	case answer.Yours:
		return c.takeOver(ctx, net, runner, answer, m)
	}
	return &words.Word{Key: "chat.no_runner"}
}

// takeOver takes on m's chat, which runner handed over: this device first
// catches up with runner's copy, so its turn doesn't answer from a stale
// one.
func (c *Chats) takeOver(ctx context.Context, net *peers, runner string, answer HandedOff, m Queued) error {
	if answer.Summary == nil || answer.Summary.Chat != m.Chat {
		return fmt.Errorf("%s handed this chat over without its copy of it", runner)
	}
	if err := c.catchUp(ctx, net, runner, *answer.Summary); err != nil {
		return &words.Word{Key: "chat.couldnt_catch_up", Args: words.Args{"device": runner}}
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
	if on := c.thinkOn(); on != "" {
		// A turn running or messages waiting here keep the chat here.
		busy, err := c.busyWith(ctx, m.Chat)
		if err != nil {
			return "", err
		}
		if !busy {
			return on, nil
		}
	}
	return "", c.takeOn(ctx, m, runner)
}

// takeOnFor takes m's chat on here because away, the device that would
// answer it, can't be reached. A device that thinks on another doesn't, so
// no other model starts answering by itself.
func (c *Chats) takeOnFor(ctx context.Context, m Queued, away string) error {
	if c.thinkOn() != "" {
		return &words.Word{Key: "chat.offline", Args: words.Args{"device": away}}
	}
	return c.takeOn(ctx, m, away)
}

// takeOn queues m here, so this device runs its chat: it is the chat's
// runner already, or runner handed the chat over or is away.
func (c *Chats) takeOn(ctx context.Context, m Queued, runner string) error {
	if !c.canRun() {
		if runner == "" || runner == c.config.Device() {
			return errNothingAnswers
		}
		return &words.Word{Key: "chat.away_nothing_answers", Args: words.Args{"device": runner}}
	}
	return c.queueHere(ctx, m)
}

var errNothingAnswers error = &words.Word{Key: "model.nothing_answers"}

// canRun reports whether this device has a model to answer with.
func (c *Chats) canRun() bool {
	_, err := c.config.Agent()
	return err == nil
}

// thinkOn names the device whose model answers the chats this device would
// answer itself, or "" when this device answers them.
func (c *Chats) thinkOn() string {
	on := c.config.ThinkOn()
	if on == c.config.Device() {
		return ""
	}
	return on
}

// handTo sends runner a message for the chat it runs.
func (c *Chats) handTo(ctx context.Context, net *peers, runner string, h Handoff) (HandedOff, error) {
	ctx, cancel := context.WithTimeout(ctx, handOffWait)
	defer cancel()
	var answer HandedOff
	return answer, net.call(ctx, runner, "POST", "/chats/"+h.Message.Chat+"/messages", h, &answer)
}

// receive takes a message a peer sent for a chat it thinks this device
// runs. A chat with a turn running here, or messages queued here, gets it
// queued; so does any chat when the sender has no model, if this device
// has one. An idle chat goes to the sender, the device the person is using.
func (c *Chats) receive(ctx context.Context, from string, h Handoff) (HandedOff, error) {
	c.handing.Lock()
	defer c.handing.Unlock()
	chat := h.Message.Chat
	if gone, err := c.deleted(ctx, chat); err != nil || gone {
		return HandedOff{}, cmp.Or(err, errDeleted)
	}
	last, _, err := c.lastEvent(ctx, chat)
	if err != nil {
		return HandedOff{}, err
	}
	if c.handedTo(chat, last) == from {
		return c.giveTo(ctx, chat, from, last) // a second message, sent before the first was taken on
	}
	runner, err := c.runnerOf(ctx, chat)
	if err != nil {
		return HandedOff{}, err
	}
	if runner == from {
		// The device this one thinks runs the chat says this one does: it
		// handed the chat here, and this device hasn't taken it on yet.
		return HandedOff{Queued: true}, c.takeOn(ctx, h.Message, from)
	}
	if runner != "" && runner != c.config.Device() {
		return HandedOff{Runner: runner}, nil
	}
	busy, err := c.busyWith(ctx, chat)
	if err != nil {
		return HandedOff{}, err
	}
	if busy || !h.CanRun {
		return HandedOff{Queued: true}, c.takeOn(ctx, h.Message, from)
	}
	return c.giveTo(ctx, chat, from, last)
}

// giveTo hands an idle chat, whose last event is last, to a peer, with
// this device's copy of it.
func (c *Chats) giveTo(ctx context.Context, chat, to, last string) (HandedOff, error) {
	s, err := c.summary(ctx, chat)
	if err != nil {
		return HandedOff{}, err
	}
	c.mu.Lock()
	c.handed[chat] = handedOff{to: to, last: last, at: time.Now()}
	c.mu.Unlock()
	return HandedOff{Yours: true, Summary: &s}, nil
}

// handedOff is a chat this device handed to a peer, as it was then.
type handedOff struct {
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

// runnerOf names the device that runs chat's turns, as this device knows:
// this one if it runs a turn of the chat or has messages queued for it, a
// peer that says it does, the peer this device just handed the chat to, or
// else the device that stored the chat's last event. It is "" for a chat no
// one has run.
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
