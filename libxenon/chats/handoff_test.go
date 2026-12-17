package chats

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon-core/libxenon/internal/nettest"
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

// A message sent while a turn of the chat runs on another device waits
// there for that device's next turn, shows in the sender's queue, and the
// sender's stop stops the turn there. Sent to the idle chat, a message is
// answered on the device it was sent from.
func TestMessagesGoToTheChatsRunner(t *testing.T) {
	control := nettest.Control(t)
	mac, phone := newWaitingDevice(t, "mac"), newWaitingDevice(t, "phone")
	mac.join(t, control)
	phone.join(t, control)
	ctx := t.Context()

	sent, err := mac.Send(ctx, "", "turn on the lights", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	if got := mac.parrot.turnStarts(t); got != "turn on the lights" {
		t.Fatalf("the mac answers %q", got)
	}
	eventually(t, "the phone hears the mac runs the chat", func() bool { return phone.holder(ctx, chat) == mac.name })
	if _, err := phone.Send(ctx, chat, "in the hall", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the phone's queue shows the message", func() bool {
		queue, _ := phone.Queue(ctx, chat)
		return len(queue) == 1 && queue[0].Text == "in the hall" && queue[0].From == phone.name
	})

	if err := phone.Stop(ctx, chat); err != nil {
		t.Fatal(err)
	}
	if got := mac.parrot.turnStarts(t); got != "in the hall" {
		t.Fatalf("after the stop, the mac answers %q", got)
	}
	mac.parrot.reply <- struct{}{}
	<-mac.parrot.replied
	want := []string{"turn on the lights", "in the hall", "ok"}
	eventually(t, "the phone holds the chat", func() bool { return slices.Equal(phone.said(chat), want) })
	eventually(t, "the phone hears the mac's turn is done", func() bool { return phone.app.turnOf(chat) == mac.name+" done" })

	if _, err := phone.Send(ctx, chat, "thanks", ""); err != nil {
		t.Fatal(err)
	}
	if got := phone.parrot.turnStarts(t); got != "thanks" {
		t.Fatalf("the phone answers %q", got)
	}
	phone.parrot.reply <- struct{}{}
	<-phone.parrot.replied
	want = append(want, "thanks", "ok")
	eventually(t, "the mac holds the phone's turn", func() bool { return slices.Equal(mac.said(chat), want) })
	eventually(t, "the mac hears the phone's turn is done", func() bool { return mac.app.turnOf(chat) == phone.name+" done" })
}

// A device that can't reach the device that runs a chat, and whose link to
// it is down, takes the chat over.
func TestTakingOverFromADeviceThatIsAway(t *testing.T) {
	control := nettest.Control(t)
	mac, phone := newDevice(t, "mac"), newDevice(t, "phone")
	mac.join(t, control)
	phone.join(t, control)
	ctx := t.Context()

	sent, err := mac.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	eventually(t, "the phone holds the chat", func() bool { return len(phone.said(chat)) == 2 })

	mac.node.Close()
	if _, err := phone.Send(ctx, chat, "are you there?", ""); err != nil {
		t.Fatal(err)
	}
	want := []string{"hi", "ok", "are you there?", "ok"}
	eventually(t, "the phone answers", func() bool { return slices.Equal(phone.said(chat), want) })
}

// A device that thinks on another hands that device the chats it would
// answer itself, even with a model of its own, and with that device away,
// sending fails rather than have its own model answer.
func TestThinkingOnAnotherDevice(t *testing.T) {
	control := nettest.Control(t)
	mac, phone := newDevice(t, "mac"), openDevice(t, "phone", &parrot{}, "mac")
	mac.join(t, control)
	phone.join(t, control)
	ctx := t.Context()

	sent, err := phone.Send(ctx, "", "what's on today?", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	want := []string{"what's on today?", "ok"}
	for _, d := range []*device{mac, phone} {
		eventually(t, d.name+" holds the mac's answer", func() bool { return slices.Equal(d.said(chat), want) })
	}
	if got := mac.app.turnOf(chat); got != mac.name+" done" {
		t.Errorf("the mac's turn is %q", got)
	}

	mac.node.Close()
	if _, err := phone.Send(ctx, chat, "and tomorrow?", ""); err == nil || !isWord(err, "chat.offline") {
		t.Fatalf("with the mac away, sending says %v", err)
	}
	if queue, _ := phone.localQueue(ctx, chat); len(queue) > 0 {
		t.Errorf("the phone queued %+v to answer itself", queue)
	}
}

// Messages waiting on a device that comes to think on another, with no
// model of its own, go to that device once the running turn ends.
func TestThinkingOnAnotherDeviceMidQueue(t *testing.T) {
	control := nettest.Control(t)
	mac, phone := newWaitingDevice(t, "mac"), newWaitingDevice(t, "phone")
	mac.join(t, control)
	phone.join(t, control)
	ctx := t.Context()

	sent, err := phone.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	phone.parrot.turnStarts(t)
	if _, err := phone.Send(ctx, chat, "and then?", ""); err != nil {
		t.Fatal(err)
	}
	phone.thinkOn(mac.name)
	phone.parrot.reply <- struct{}{}

	if got := mac.parrot.turnStarts(t); got != "and then?" {
		t.Fatalf("the mac answers %q", got)
	}
	eventually(t, "the phone's queue empties", func() bool {
		queue, _ := phone.localQueue(ctx, chat)
		return len(queue) == 0
	})
	mac.parrot.reply <- struct{}{}
}

// A message sent on the answering device while it runs another device's
// turn waits, is answered once that turn fails, and is then told as
// waiting on neither device.
func TestAMessageWaitingBehindAFailedTurn(t *testing.T) {
	control := nettest.Control(t)
	pixel, pc := newWaitingDevice(t, "pixel"), openDevice(t, "pc", &parrot{}, "pixel")
	pixel.join(t, control)
	pc.join(t, control)
	ctx := t.Context()

	ring, err := pc.Send(ctx, "", "ring my phone", "")
	if err != nil {
		t.Fatal(err)
	}
	pixel.parrot.turnStarts(t)
	plugin, err := pixel.Send(ctx, "", "make a plugin", "")
	if err != nil {
		t.Fatal(err)
	}
	if queue := pixel.app.queueOf(plugin.Chat); len(queue) != 1 {
		t.Fatalf("while the pc's turn runs, the pixel's queue is %+v", queue)
	}
	pixel.parrot.fail <- errors.New("connection reset by peer")
	if got := pixel.parrot.turnStarts(t); got != "make a plugin" {
		t.Fatalf("after the failed turn, the pixel answers %q", got)
	}
	pixel.parrot.reply <- struct{}{}
	<-pixel.parrot.replied

	for _, d := range []*device{pixel, pc} {
		for _, chat := range []string{ring.Chat, plugin.Chat} {
			eventually(t, d.name+" hears nothing waits", func() bool { return len(d.app.queueOf(chat)) == 0 })
		}
	}
	eventually(t, "the pc hears the ring's turn failed", func() bool { return pc.app.turnOf(ring.Chat) == "pixel failed" })
}

// A device with no model refuses a message sent to it in its own name.
func TestADeviceWithNoModelSaysSo(t *testing.T) {
	mac := newDevice(t, "mac")
	mac.noModel.Store(true)
	m := Queued{ID: "m1", Chat: "c1", Text: "hi", From: "phone"}
	_, err := mac.receive(t.Context(), "phone", Forwarded{Message: m})
	var w *words.Word
	if !errors.As(err, &w) || w.Key != "chat.nothing_answers_on" || w.Args["device"] != mac.name {
		t.Errorf("the mac refused with %v", err)
	}
}

// A device that holds an idle chat hands it to the device a message comes
// from; a second message from it, sent before it took the chat on, is
// handed over too, with the same lease rather than a newer one.
func TestASecondMessageIsHandedOverToo(t *testing.T) {
	mac := newDevice(t, "mac")
	mac.Ready()
	ctx := t.Context()
	sent, err := mac.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	// Idle once the turn ends, a little after its reply is stored.
	eventually(t, "the mac's turn is done", func() bool { return mac.app.turnOf(chat) == mac.name+" done" })
	for _, id := range []string{"m2", "m3"} {
		m := Queued{ID: id, Chat: chat, Text: "from the phone", From: "phone"}
		answer, err := mac.receive(ctx, "phone", Forwarded{Message: m, CanRun: true})
		if err != nil || !answer.Yours || answer.Summary == nil || answer.Lease != (Lease{Holder: "phone", Epoch: 2}) {
			t.Fatalf("%s got %+v, %v", id, answer, err)
		}
	}
	if queue, _ := mac.localQueue(ctx, chat); len(queue) > 0 {
		t.Errorf("the mac queued %+v", queue)
	}
}

// A device an idle chat is handed to catches up with the other's copy
// before it answers, so its turn answers from the whole chat.
func TestTakingOverCatchesUpFirst(t *testing.T) {
	control := nettest.Control(t)
	mac, phone := newDevice(t, "mac"), newDevice(t, "phone")
	mac.join(t, control)
	phone.join(t, control)
	ctx := t.Context()
	sent, err := mac.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	eventually(t, "the phone holds the chat", func() bool { return len(phone.said(chat)) == 2 })
	// The mac holds a step the phone hasn't heard of.
	if err := mac.add(ctx, nil, "", chat, []*session.Event{replied(time.Now().UTC(), genai.NewPartFromText("more"))}); err != nil {
		t.Fatal(err)
	}

	if _, err := phone.Send(ctx, chat, "next", ""); err != nil {
		t.Fatal(err)
	}
	want := []string{"hi", "ok", "more", "next", "ok"}
	for _, d := range []*device{mac, phone} {
		eventually(t, d.name+" holds the phone's turn after the mac's step", func() bool { return slices.Equal(d.said(chat), want) })
		if list, _ := d.List(ctx); len(list) != 1 {
			t.Errorf("%s lists %d chats, so the chat forked", d.name, len(list))
		}
	}
}

// A message for a deleted chat doesn't bring it back: one sent from a peer
// is refused, and one queued here is dropped. Renaming it says it was
// deleted.
func TestADeletedChatStaysDeleted(t *testing.T) {
	mac := newDevice(t, "mac")
	mac.Ready()
	ctx := t.Context()
	sent, err := mac.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	eventually(t, "the mac answers", func() bool { return len(mac.said(chat)) == 2 })
	if err := mac.Delete(ctx, chat); err != nil {
		t.Fatal(err)
	}
	if err := mac.Rename(ctx, chat, "lights"); !isWord(err, "chat.deleted") {
		t.Errorf("renaming the deleted chat says %v", err)
	}

	m := Queued{ID: "m2", Chat: chat, Text: "again", From: "phone", Arrived: time.Now().UTC()}
	if _, err := mac.receive(ctx, "phone", Forwarded{Message: m, CanRun: true}); err == nil {
		t.Error("the mac took a message for the deleted chat")
	}
	if err := mac.db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	mac.ring()
	eventually(t, "the mac drops the message", func() bool {
		queue, _ := mac.localQueue(ctx, chat)
		return len(queue) == 0
	})
	if list, _ := mac.List(ctx); len(list) != 0 {
		t.Errorf("the deleted chat is back: %+v", list)
	}
}

// Sending a new chat's first message again, as after an error, with the
// same message ID, goes to the same chat and isn't answered twice.
func TestSendingANewChatAgain(t *testing.T) {
	mac := newDevice(t, "mac")
	mac.Ready()
	ctx := t.Context()
	first, err := mac.Send(ctx, "", "hi", "m1")
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the mac answers", func() bool { return len(mac.said(first.Chat)) == 2 })
	again, err := mac.Send(ctx, "", "hi", "m1")
	if err != nil || again != first {
		t.Fatalf("sent again, it went to %+v, %v; first to %+v", again, err, first)
	}
	eventually(t, "the queue empties", func() bool {
		queue, _ := mac.localQueue(ctx, first.Chat)
		return len(queue) == 0
	})
	if n := mac.parrot.answered.Load(); n != 1 {
		t.Errorf("the mac answered %d turns, not 1", n)
	}
	if list, _ := mac.List(ctx); len(list) != 1 {
		t.Errorf("the mac lists %d chats, not 1", len(list))
	}
}

// A message too long to send fails at once, and a runner that says no to
// a message isn't taken over: it is there.
func TestARunnerThatSaysNoIsntTakenOver(t *testing.T) {
	control := nettest.Control(t)
	mac, phone := newWaitingDevice(t, "mac"), newDevice(t, "phone")
	mac.join(t, control)
	phone.join(t, control)
	ctx := t.Context()
	if _, err := phone.Send(ctx, "", strings.Repeat("a", maxText+1), ""); err == nil {
		t.Error("a message over the limit was sent")
	}

	sent, err := mac.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	mac.parrot.turnStarts(t)
	eventually(t, "the phone hears the mac runs the chat", func() bool { return phone.holder(ctx, sent.Chat) == mac.name })
	mac.setLeaving(true) // it takes no message now
	if _, err := phone.Send(ctx, sent.Chat, "and you?", ""); err == nil {
		t.Error("the mac took a message while leaving")
	}
	if queue, _ := phone.localQueue(ctx, sent.Chat); len(queue) > 0 {
		t.Errorf("the phone took the chat over: %+v", queue)
	}
	mac.setLeaving(false)
	mac.parrot.reply <- struct{}{}
}

// A message sent to a device whose own model can't answer gets why.
func TestSendSaysWhyNothingAnswersHere(t *testing.T) {
	why := &words.Word{Key: "model.key_missing"}
	c, err := Open(Config{
		Dir:      t.TempDir(),
		Device:   func() string { return "mac" },
		Agent:    func() (Agent, error) { return nil, why },
		Wake:     func(context.Context, string) {},
		Answerer: func() string { return "" },
		Tell:     func(string, any) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if _, err := c.Send(t.Context(), "", "hi", ""); err != why {
		t.Fatalf("sending got %v, want %v", err, why)
	}
}

// A device that can't reach the device that runs a chat while their link
// is up doesn't take the chat over: that device is only slow, and may be
// answering it.
func TestASlowRunnerIsntTakenOver(t *testing.T) {
	defer func(forward, verdict time.Duration) { forwardWait, linkVerdictWait = forward, verdict }(forwardWait, linkVerdictWait)
	forwardWait, linkVerdictWait = time.Second, 2*time.Second
	control := nettest.Control(t)
	mac, phone := newWaitingDevice(t, "mac"), newDevice(t, "phone")
	mac.join(t, control)
	phone.join(t, control)
	ctx := t.Context()
	sent, err := mac.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	mac.parrot.turnStarts(t)
	eventually(t, "the phone hears the mac runs the chat", func() bool { return phone.holder(ctx, sent.Chat) == mac.name })

	mac.handing.Lock() // as busy as can be
	_, err = phone.Send(ctx, sent.Chat, "and you?", "")
	mac.handing.Unlock()
	if !isWord(err, "chat.couldnt_reach") {
		t.Errorf("sending to the slow mac says %v", err)
	}
	if queue, _ := phone.localQueue(ctx, sent.Chat); len(queue) > 0 || phone.holder(ctx, sent.Chat) != mac.name {
		t.Errorf("the phone took the chat over: %+v", queue)
	}
	mac.parrot.reply <- struct{}{}
}

// A device that hears a newer lease naming another device stops the turn
// it runs of that chat, and its messages still waiting are answered once,
// not here and there.
func TestATakenOverTurnStops(t *testing.T) {
	control := nettest.Control(t)
	mac, phone := newWaitingDevice(t, "mac"), newDevice(t, "phone")
	mac.parrot.stopped = make(chan error, 1)
	mac.join(t, control)
	phone.join(t, control)
	ctx := t.Context()
	sent, err := mac.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	mac.parrot.turnStarts(t)
	if _, err := mac.Send(ctx, chat, "and then", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the phone hears the mac runs the chat", func() bool { return phone.holder(ctx, chat) == mac.name })

	if err := phone.claim(ctx, chat); err != nil { // as when its link to the mac was down
		t.Fatal(err)
	}
	select {
	case <-mac.parrot.stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("the mac's turn didn't stop")
	}
	go func() { // the waiting message may come back to the mac, where it was sent
		for {
			select {
			case mac.parrot.reply <- struct{}{}:
			case <-ctx.Done():
				return
			}
		}
	}()
	answered := func(d *device) int { return strings.Count(strings.Join(d.said(chat), "|"), "and then|ok") }
	for _, d := range []*device{mac, phone} {
		eventually(t, d.name+" holds the answer once", func() bool { return answered(d) == 1 })
	}
}

// A device handed an idle chat holds it from then on, while it catches up
// and after: a message a peer sends it meanwhile waits there, rather than
// the chat going back and forth, which would run two turns of it at once.
func TestAChatHandedHereStaysWhileItCatchesUp(t *testing.T) {
	control := nettest.Control(t)
	mac, phone := newDevice(t, "mac"), newDevice(t, "phone")
	mac.join(t, control)
	phone.join(t, control)
	ctx := t.Context()
	sent, err := mac.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	eventually(t, "the mac's turn is done", func() bool { return mac.app.turnOf(chat) == mac.name+" done" })
	eventually(t, "the phone hears the mac runs the chat", func() bool { return phone.holder(ctx, chat) == mac.name })

	catchingUp := phone.chatLock(chat)
	catchingUp.Lock() // as when catching up takes long
	fromPhone := make(chan error, 1)
	go func() {
		_, err := phone.Send(ctx, chat, "from the phone", "")
		fromPhone <- err
	}()
	eventually(t, "the mac hands the chat to the phone", func() bool { return mac.holder(ctx, chat) == phone.name })
	if _, err := mac.Send(ctx, chat, "from the mac", ""); err != nil {
		t.Fatal(err)
	}
	handed := Lease{Holder: phone.name, Epoch: 2}
	for _, d := range []*device{mac, phone} {
		if l, _ := d.lease(ctx, chat); l != handed {
			t.Errorf("%s has the lease %+v, not %+v", d.name, l, handed)
		}
	}
	catchingUp.Unlock()
	if err := <-fromPhone; err != nil {
		t.Fatal(err)
	}
	for _, d := range []*device{mac, phone} {
		eventually(t, d.name+" holds both answered once", func() bool {
			said := strings.Join(d.said(chat), "|")
			return strings.Count(said, "from the phone") == 1 && strings.Count(said, "from the mac") == 1 &&
				strings.Count(said, "ok") == 2
		})
	}
	if l, _ := phone.lease(ctx, chat); l != handed {
		t.Errorf("the phone ends with the lease %+v, not %+v", l, handed)
	}
}

// A chat deleted while a peer's copy is being taken in stays deleted: what
// comes after the delete isn't taken in.
func TestADeleteWinsOverACopyComingIn(t *testing.T) {
	mac, pc := newDevice(t, "mac"), newDevice(t, "pc")
	mac.Ready()
	ctx := t.Context()
	sent, err := mac.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	eventually(t, "the mac answers", func() bool { return len(mac.said(chat)) == 2 })
	copyChat(t, mac, pc, chat)
	if err := pc.Delete(ctx, chat); err != nil {
		t.Fatal(err)
	}
	events, err := mac.eventsSince(ctx, chat, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err := pc.add(ctx, nil, "", chat, events); err != nil {
		t.Fatal(err)
	}
	if held, _ := pc.eventsSince(ctx, chat, time.Time{}); len(held) > 0 {
		t.Errorf("the deleted chat took in %d events", len(held))
	}
}

// A device catches its copy of a chat up with its peers' before a turn of
// it starts, so the turn answers from the whole chat.
func TestATurnStartsCaughtUp(t *testing.T) {
	control := nettest.Control(t)
	mac, phone := newWaitingDevice(t, "mac"), newDevice(t, "phone")
	mac.join(t, control)
	phone.join(t, control)
	ctx := t.Context()
	sent, err := mac.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	mac.parrot.turnStarts(t)
	mac.parrot.reply <- struct{}{}
	<-mac.parrot.replied
	eventually(t, "the phone holds the chat", func() bool { return len(phone.said(chat)) == 2 })
	// The phone holds a step the mac hasn't heard of.
	if err := phone.add(ctx, nil, "", chat, []*session.Event{replied(time.Now().UTC(), genai.NewPartFromText("more"))}); err != nil {
		t.Fatal(err)
	}

	if _, err := mac.Send(ctx, chat, "next", ""); err != nil {
		t.Fatal(err)
	}
	mac.parrot.turnStarts(t)
	if said := mac.said(chat); !slices.Contains(said, "more") {
		t.Errorf("the mac's turn starts from %q", said)
	}
	mac.parrot.reply <- struct{}{}
	<-mac.parrot.replied
}

// A message queued for a chat that another device wrote first, and that no
// device holds yet, isn't answered here: that device holds the chat.
func TestAChatsFirstWriterHoldsIt(t *testing.T) {
	mac, pc := newDevice(t, "mac"), newDevice(t, "pc")
	pc.Ready()
	ctx := t.Context()
	sent, err := pc.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	eventually(t, "the pc answers", func() bool { return len(pc.said(chat)) == 2 })
	copyChat(t, pc, mac, chat)
	if err := mac.enqueue(ctx, Queued{ID: "next", Chat: chat, Text: "next", From: mac.name, Arrived: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if got := mac.next(ctx, nil); got != "" {
		t.Errorf("the mac would answer %q", got)
	}
}

// A device that gives a chat back, not caught up with it, sends the device
// it gave it to what waits for it, and doesn't take the chat on again: that
// device answers.
func TestAChatGivenBackIsAnsweredThere(t *testing.T) {
	control := nettest.Control(t)
	mac, phone := newDevice(t, "mac"), newDevice(t, "phone")
	mac.join(t, control)
	phone.join(t, control)
	ctx := t.Context()
	sent, err := mac.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	eventually(t, "the phone holds the chat", func() bool { return len(phone.said(chat)) == 2 })
	eventually(t, "the phone hears the mac runs the chat", func() bool { return phone.holder(ctx, chat) == mac.name })
	handed := Lease{Holder: phone.name, Epoch: 2}
	for _, d := range []*device{mac, phone} {
		if err := d.setLease(ctx, chat, handed); err != nil {
			t.Fatal(err)
		}
	}

	m := Queued{ID: "next", Chat: chat, Text: "next", From: phone.name, Arrived: time.Now().UTC()}
	// With no copy to catch up with, as when catching up fails.
	if err := phone.takeOver(ctx, phone.node, mac.name, Receipt{Yours: true, Lease: handed}, m); err != nil {
		t.Fatal(err)
	}
	want := []string{"hi", "ok", "next", "ok"}
	back := Lease{Holder: mac.name, Epoch: 3}
	for _, d := range []*device{mac, phone} {
		eventually(t, d.name+" holds the mac's answer", func() bool { return slices.Equal(d.said(chat), want) })
		eventually(t, d.name+" has the mac hold the chat", func() bool { l, _ := d.lease(ctx, chat); return l == back })
	}
}
