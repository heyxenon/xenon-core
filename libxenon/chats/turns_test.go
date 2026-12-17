package chats

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/genai"

	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

// parrot stands in for thinking: it stores the messages its chat doesn't
// hold yet, streams "ok", and stores "ok" as its reply; given only messages
// the chat holds and has answered, it answers nothing. A parrot made by
// newParrot waits for the test to let each turn reply; a bare one replies
// at once.
type parrot struct {
	chats    *Chats
	started  chan []string // the texts each turn answers, as it starts
	reply    chan struct{} // lets the running turn reply
	fail     chan error    // or has it fail
	replied  chan struct{} // rung once it has
	stopped  chan error    // if set, a stopped turn stores what it wrote, as thinking does, and sends how that went
	answered atomic.Int32  // the turns it answered
}

func (p *parrot) Answer(ctx context.Context, chat string, messages []thinking.Message, onParts func([]*genai.Part)) error {
	held, err := p.chats.eventsSince(ctx, chat, time.Time{})
	if err != nil {
		return err
	}
	stored := map[string]bool{}
	for _, e := range held {
		for _, m := range thinking.Said(e) {
			stored[m.ID] = true
		}
	}
	fresh := slices.DeleteFunc(slices.Clone(messages), func(m thinking.Message) bool { return stored[m.ID] })
	if len(fresh) == 0 && len(held) > 0 && held[len(held)-1].Author == thinking.AppName {
		return nil
	}
	p.answered.Add(1)
	var texts []string
	for _, m := range messages {
		texts = append(texts, m.Text)
	}
	if len(fresh) > 0 {
		if err := storeIn(ctx, p.chats.Service(), chat, asked(time.Now(), fresh...)); err != nil {
			return err
		}
	}
	onParts([]*genai.Part{genai.NewPartFromText("ok")})
	if p.reply != nil {
		p.started <- texts
		select {
		case <-p.reply:
		case err := <-p.fail:
			return err
		case <-ctx.Done():
			if p.stopped != nil {
				p.stopped <- storeIn(context.WithoutCancel(ctx), p.chats.Service(), chat, replied(time.Now(), genai.NewPartFromText("o")))
			}
			return context.Cause(ctx)
		}
	}
	err = storeIn(ctx, p.chats.Service(), chat, replied(time.Now(), genai.NewPartFromText("ok")))
	if p.reply != nil {
		p.replied <- struct{}{}
	}
	return err
}

func newParrot(c *Chats) *parrot {
	return &parrot{chats: c, started: make(chan []string, 10), reply: make(chan struct{}), fail: make(chan error), replied: make(chan struct{}, 10)}
}

// answering opens chats whose turns a parrot answers, and runs them.
func answering(t *testing.T) (*Chats, *parrot) {
	c, _ := open(t)
	p := newParrot(c)
	c.config.Agent = func() (Agent, error) { return p, nil }
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	c.Ready()
	go c.Run(ctx)
	return c, p
}

func (p *parrot) turnStarts(t *testing.T) string {
	select {
	case texts := <-p.started:
		return strings.Join(texts, "+")
	case <-time.After(10 * time.Second):
		t.Fatal("no turn started")
		return ""
	}
}

// Messages sent while a turn runs wait, and the next turn answers them
// together, except one taken off the queue. Stopping a turn keeps the queue.
func TestQueue(t *testing.T) {
	c, p := answering(t)
	ctx := t.Context()
	first, err := c.Send(ctx, "", "turn on the lights", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.turnStarts(t); got != "turn on the lights" {
		t.Fatalf("the first turn answers %q", got)
	}
	chat := first.Chat
	c.Send(ctx, chat, "in the hall", "")
	never, _ := c.Send(ctx, chat, "and the porch", "")
	c.Send(ctx, chat, "and the kitchen", "")
	if err := c.Unqueue(ctx, chat, never.Message); err != nil {
		t.Fatal(err)
	}
	if err := c.Unqueue(ctx, chat, first.Message); err == nil {
		t.Error("the message being answered was taken off the queue")
	}
	if queue, _ := c.Queue(ctx, chat); len(queue) != 2 || queue[0].Text != "in the hall" || queue[0].From != "mac" {
		t.Errorf("the queue is %+v", queue)
	}

	p.reply <- struct{}{}
	<-p.replied
	if got := p.turnStarts(t); got != "in the hall+and the kitchen" {
		t.Fatalf("the second turn answers %q", got)
	}
	c.Send(ctx, chat, "thanks", "")
	c.Stop(ctx, chat)
	if got := p.turnStarts(t); got != "thanks" {
		t.Fatalf("after the stop, the next turn answers %q", got)
	}
	p.reply <- struct{}{}
	<-p.replied

	history, err := c.History(ctx, chat)
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, m := range history {
		for _, part := range m.Parts {
			said = append(said, part.Text)
		}
	}
	want := []string{"turn on the lights", "ok", "in the hall", "and the kitchen", "thanks", "ok"}
	if !slices.Equal(said, want) {
		t.Errorf("the chat holds %q, want %q", said, want)
	}
}

// A message whose turn was cut short by the app closing stays queued, and
// is answered when the app opens again.
func TestQueueSurvivesClosing(t *testing.T) {
	dir := t.TempDir()
	c, _ := openIn(t, dir)
	p := newParrot(c)
	c.config.Agent = func() (Agent, error) { return p, nil }
	ctx, closing := context.WithCancel(t.Context())
	c.Ready()
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		c.Run(ctx)
	}()
	sent, err := c.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	p.turnStarts(t)
	closing()
	<-ran
	c.Close()

	again, _ := openIn(t, dir)
	if queue, _ := again.Queue(t.Context(), sent.Chat); len(queue) != 1 || queue[0].Text != "hi" {
		t.Fatalf("reopened, the queue is %+v", queue)
	}
	p = newParrot(again)
	again.config.Agent = func() (Agent, error) { return p, nil }
	again.Ready()
	go again.Run(t.Context())
	if got := p.turnStarts(t); got != "hi" {
		t.Fatalf("reopened, the turn answers %q", got)
	}
}

// Taking back a message that no longer waits tells the app the queue
// again, as the app that showed it waiting is behind.
func TestUnqueueingWhatNoLongerWaits(t *testing.T) {
	c, told := open(t)
	c.config.Agent = func() (Agent, error) { return &parrot{}, nil }
	ctx := t.Context()
	sent, err := c.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	c.db.Delete(&Queued{}, "id = ?", sent.Message) // answered meanwhile, as the app missed
	before := len(*told)
	if err := c.Unqueue(ctx, sent.Chat, sent.Message); !errors.Is(err, errNotWaiting) {
		t.Fatalf("taking it back says %v", err)
	}
	if !slices.Contains((*told)[before:], "queue") {
		t.Errorf("after taking it back, the app was told %q", (*told)[before:])
	}
}

// Deleting a chat while its turn runs waits for the turn to end, so what the
// turn stores as it stops lands before the chat goes, not in a chat that is
// gone.
func TestDeleteWaitsForTheTurn(t *testing.T) {
	c, p := answering(t)
	p.stopped = make(chan error, 1)
	ctx := t.Context()
	sent, err := c.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	p.turnStarts(t)
	if err := c.Delete(ctx, sent.Chat); err != nil {
		t.Fatal(err)
	}
	if err := <-p.stopped; err != nil {
		t.Errorf("the stopped turn couldn't store: %v", err)
	}
	if chats, _ := c.List(ctx); len(chats) > 0 {
		t.Errorf("after the delete, the chats are %+v", chats)
	}
}
