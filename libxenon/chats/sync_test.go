package chats

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
	"tailscale.com/tstest/integration/testcontrol"

	"github.com/heyxenon/xenon/libxenon/internal/nettest"
	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/thinking"
)

const testPort = 8790

// device is a device of a network run inside the test, whose chats a
// parrot answers.
type device struct {
	*Chats
	name   string
	app    *app
	parrot *parrot
	node   *network.Node // nil until it joins
}

// app keeps what a device's chats told it. When holdSteps is set, the next
// step told closes heldStep and waits until the test closes holdSteps.
type app struct {
	mu        sync.Mutex
	steps     map[string]int    // the steps told of each chat
	turns     map[string]string // the last turn told of each chat, as "device state"
	holdSteps chan struct{}
	heldStep  chan struct{}
}

func (a *app) tell(topic string, v any) {
	a.mu.Lock()
	var hold, held chan struct{}
	switch topic {
	case "step":
		a.steps[v.(step).Chat]++
		hold, held = a.holdSteps, a.heldStep
		a.holdSteps, a.heldStep = nil, nil
	case "turn":
		t := v.(turnNews)
		a.turns[t.Chat] = t.Device + " " + string(t.State)
	}
	a.mu.Unlock()
	if hold != nil {
		close(held)
		<-hold
	}
}

func (a *app) turnOf(chat string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.turns[chat]
}

func (a *app) stepsOf(chat string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.steps[chat]
}

// newDevice opens a device's chats, answered by a parrot that replies at
// once. It answers them once it joins, or once it is Ready off the network.
func newDevice(t *testing.T, name string) *device {
	return openDevice(t, name, &parrot{}, "")
}

// newWaitingDevice is newDevice with a parrot that waits for the test to
// let each turn reply.
func newWaitingDevice(t *testing.T, name string) *device {
	return openDevice(t, name, newParrot(nil), "")
}

// openDevice opens a device's chats, answered by p, or by the device
// thinkOn when it names one.
func openDevice(t *testing.T, name string, p *parrot, thinkOn string) *device {
	d := &device{name: name, app: &app{steps: map[string]int{}, turns: map[string]string{}}, parrot: p}
	c, err := Open(Config{
		Dir:     t.TempDir(),
		Device:  func() string { return d.name },
		Agent:   func() (Agent, error) { return p, nil },
		ThinkOn: func() string { return thinkOn },
		Tell:    d.app.tell,
	})
	if err != nil {
		t.Fatal(err)
	}
	d.Chats, p.chats = c, c
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		c.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-ran
		c.Close()
	})
	return d
}

// join puts d on the network control runs, as bind does.
func (d *device) join(t *testing.T, control *testcontrol.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	node, err := network.Ask(ctx, network.Config{
		ControlURL:  control.HTTPTestServer.URL,
		JoinSeconds: 60,
		PeerPort:    testPort,
		Hostname:    d.name,
		Dir:         t.TempDir(),
	}, func(link string) { control.CompleteAuth(link) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { node.Close() })
	if node.Name != d.name {
		t.Fatalf("%s joined as %s", d.name, node.Name)
	}
	d.node = node
	routes := http.NewServeMux()
	node.Routes(routes)
	d.Routes(routes)
	if err := node.Serve(routes); err != nil {
		t.Fatal(err)
	}
	d.Join(context.Background(), node, testPort)
	node.OnPeers(d.SeePeers)
}

// isWord reports whether err is the word key.
func isWord(err error, key string) bool {
	var w *words.Word
	return errors.As(err, &w) && w.Key == key
}

// said lists the texts of what chat holds on d.
func (d *device) said(chat string) []string {
	history, _ := d.History(context.Background(), chat)
	var texts []string
	for _, entry := range history {
		for _, p := range entry.Parts {
			texts = append(texts, p.Text)
		}
	}
	return texts
}

func (d *device) titleOf(chat string) string {
	list, _ := d.List(context.Background())
	for _, c := range list {
		if c.ID == chat {
			return c.Title
		}
	}
	return ""
}

// eventually waits for ok to hold.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
	}
}

// A chat started on one device reaches the others with its history and
// the steps of its turn, and a rename and a deletion on any device reach
// them all.
func TestChatsReachEveryDevice(t *testing.T) {
	control := nettest.Control(t)
	mac, phone, pc := newWaitingDevice(t, "mac"), newDevice(t, "phone"), newDevice(t, "pc")
	for _, d := range []*device{mac, phone, pc} {
		d.join(t, control)
	}
	eventually(t, "mac sees the others online", func() bool {
		_, online := mac.onlinePeers()
		return len(online) == 2
	})

	sent, err := mac.Send(t.Context(), "", "turn on the lights", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	mac.parrot.turnStarts(t)
	for _, d := range []*device{phone, pc} {
		eventually(t, d.name+" hears the turn's steps", func() bool { return d.app.stepsOf(chat) > 0 })
	}
	mac.parrot.reply <- struct{}{}
	want := []string{"turn on the lights", "ok"}
	for _, d := range []*device{phone, pc} {
		eventually(t, d.name+" holds the chat", func() bool { return slices.Equal(d.said(chat), want) })
	}
	eventually(t, "pc titles the chat", func() bool { return pc.titleOf(chat) == "turn on the lights" })

	if err := phone.Rename(t.Context(), chat, "Lights"); err != nil {
		t.Fatal(err)
	}
	for _, d := range []*device{mac, pc} {
		eventually(t, d.name+" has the new title", func() bool { return d.titleOf(chat) == "Lights" })
	}

	if err := pc.Delete(t.Context(), chat); err != nil {
		t.Fatal(err)
	}
	for _, d := range []*device{mac, phone} {
		eventually(t, d.name+" deletes the chat", func() bool { return d.said(chat) == nil })
	}
	if _, err := mac.Send(t.Context(), chat, "again", ""); err == nil {
		t.Error("mac sent to the deleted chat")
	}
}

// A chat that two devices wrote apart, while one was off the network,
// settles the same on both once they meet: the way that came first keeps
// the chat, and the other splits off into a chat of its own.
func TestForkSettlesTheSameEverywhere(t *testing.T) {
	control := nettest.Control(t)
	mac, pc := newDevice(t, "mac"), newDevice(t, "pc")
	mac.join(t, control)
	pc.Ready() // it answers off the network

	sent, err := mac.Send(t.Context(), "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	eventually(t, "mac answers", func() bool { return len(mac.said(chat)) == 2 })
	copyChat(t, mac, pc, chat) // as if pc had caught up before it went away

	mac.Send(t.Context(), chat, "from the mac", "")
	eventually(t, "mac answers again", func() bool { return len(mac.said(chat)) == 4 })
	pc.Send(t.Context(), chat, "from the pc", "")
	eventually(t, "pc answers, off the network", func() bool { return len(pc.said(chat)) == 4 })

	split := forkID(chat, eventAt(t, pc, chat, 2)) // the pc's way starts there
	pc.join(t, control)
	kept := []string{"hi", "ok", "from the mac", "ok"}
	splitOff := []string{"hi", "ok", "from the pc", "ok"}
	for _, d := range []*device{mac, pc} {
		eventually(t, d.name+" keeps the mac's way in the chat", func() bool { return slices.Equal(d.said(chat), kept) })
		eventually(t, d.name+" splits off the pc's way", func() bool { return slices.Equal(d.said(split), splitOff) })
	}
	if title := mac.titleOf(split); !strings.HasPrefix(title, "hi (") {
		t.Errorf("the split-off chat is titled %q", title)
	}
}

// copyChat copies chat from one device to another as it is.
func copyChat(t *testing.T, from, to *device, chat string) {
	events, err := from.eventsSince(t.Context(), chat, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	// Through JSON, as between devices.
	body, _ := json.Marshal(events)
	var copied []*session.Event
	json.Unmarshal(body, &copied)
	if err := to.add(t.Context(), chat, copied); err != nil {
		t.Fatal(err)
	}
	s, _ := from.summary(t.Context(), chat)
	to.setTitle(t.Context(), chat, s.Title, s.TitledAt)
}

// eventAt is the ID of the event d's copy of chat holds at index i.
func eventAt(t *testing.T, d *device, chat string, i int) string {
	events, err := d.eventsSince(t.Context(), chat, time.Time{})
	if err != nil || len(events) <= i {
		t.Fatalf("%s holds %d events, %v", d.name, len(events), err)
	}
	return events[i].ID
}

// A way that split off and went on since gets the rest of it, when the chat
// it splits off into is there already: from a peer that settled the fork
// first.
func TestSplitOffTakesTheRestOfItsWay(t *testing.T) {
	pc := newDevice(t, "pc")
	now := time.Now().UTC()
	way := []*session.Event{
		asked(now, thinking.Message{ID: "m1", Text: "hi"}),
		replied(now.Add(time.Second), genai.NewPartFromText("l1")),
		replied(now.Add(2*time.Second), genai.NewPartFromText("l2")),
		replied(now.Add(3*time.Second), genai.NewPartFromText("l3")),
	}
	if err := pc.add(t.Context(), "split", way[:3]); err != nil {
		t.Fatal(err)
	}
	if err := pc.splitOff(t.Context(), "split", "hi (pc)", time.Time{}, way); err != nil {
		t.Fatal(err)
	}
	if got, want := pc.said("split"), []string{"hi", "l1", "l2", "l3"}; !slices.Equal(got, want) {
		t.Errorf("the split-off chat holds %q, want %q", got, want)
	}
}

// A message still queued on a device that comes back, which another device
// answered meanwhile, isn't answered again: the device catches up before it
// answers.
func TestNoAnswerTwiceAfterComingBack(t *testing.T) {
	control := nettest.Control(t)
	mac, phone := newDevice(t, "mac"), newDevice(t, "phone")
	mac.join(t, control)
	ctx := t.Context()
	sent, err := mac.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the mac answers", func() bool { return len(mac.said(sent.Chat)) == 2 })
	waiting := Queued{ID: sent.Message, Chat: sent.Chat, Text: "hi", Arrived: time.Now().UTC()}
	if err := phone.db.Create(&waiting).Error; err != nil {
		t.Fatal(err)
	}
	phone.ring() // as when the app opens with the message queued

	phone.join(t, control)
	eventually(t, "the phone holds the mac's answer", func() bool { return len(phone.said(sent.Chat)) == 2 })
	eventually(t, "the phone's queue empties", func() bool {
		queue, _ := phone.localQueue(ctx, sent.Chat)
		return len(queue) == 0
	})
	if n := phone.parrot.answered.Load(); n != 0 {
		t.Errorf("the phone answered %d turns", n)
	}
}

// Unless told to leave anyway, a device doesn't leave while messages wait
// on it, when no other device is online to keep its chats, or when one
// can't take a chat it is answering; nor if it can't sign out. A device
// that didn't leave goes on as before, and one leaving takes no message.
func TestLeavingKeepsTheChats(t *testing.T) {
	ctx := t.Context()
	signedOut := func() error { return nil }
	alone := newDevice(t, "alone")
	if err := alone.Leave(ctx, false, signedOut); err == nil || !isWord(err, "leave.no_one_online") {
		t.Errorf("leaving alone gave %v", err)
	}
	waiting := Queued{ID: "m1", Chat: "c1", Text: "hi", Arrived: time.Now().UTC()}
	if err := alone.db.Create(&waiting).Error; err != nil {
		t.Fatal(err)
	}
	if err := alone.Leave(ctx, false, signedOut); err == nil || !isWord(err, "leave.busy") {
		t.Errorf("leaving with a message waiting gave %v", err)
	}

	control := nettest.Control(t)
	mac, pc := newWaitingDevice(t, "mac"), newDevice(t, "pc")
	mac.join(t, control)
	pc.join(t, control)
	sent, err := mac.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	mac.parrot.turnStarts(t)
	eventually(t, "the pc holds the message", func() bool { return len(pc.said(sent.Chat)) == 1 })
	// The pc holds a step of the chat the mac lacks, which the mac can't
	// take while it answers the chat.
	if err := pc.add(ctx, sent.Chat, []*session.Event{replied(time.Now().UTC(), genai.NewPartFromText("from the pc"))}); err != nil {
		t.Fatal(err)
	}
	if err := pc.Leave(ctx, false, signedOut); err == nil {
		t.Error("the pc left though the mac didn't take its copy")
	}
	if err := pc.Leave(ctx, true, func() error { return errors.New("no server") }); err == nil {
		t.Error("the pc left though it couldn't sign out")
	}
	if _, err := pc.Send(ctx, "", "still here", ""); err != nil {
		t.Errorf("after not leaving, the pc can't send: %v", err)
	}
	mac.parrot.reply <- struct{}{}

	pc.setLeaving(true) // as while it hands its chats over
	if _, err := pc.Send(ctx, "", "too late", ""); !errors.Is(err, errLeaving) {
		t.Errorf("sending while leaving gave %v", err)
	}
	if err := pc.Leave(ctx, true, signedOut); err != nil {
		t.Errorf("leaving anyway gave %v", err)
	}
}

// A step relayed after this device stored its reply is late, as the app
// shows the stored reply already; one that comes after the chat's last
// event, or after one this device hasn't copied yet, isn't.
func TestLateStepsAreDropped(t *testing.T) {
	pc := newDevice(t, "pc")
	ctx := t.Context()
	now := time.Now().UTC()
	hi := asked(now, thinking.Message{ID: "m1", Text: "hi"})
	ok := replied(now.Add(time.Second), genai.NewPartFromText("ok"))
	if err := pc.add(ctx, "c1", []*session.Event{hi, ok}); err != nil {
		t.Fatal(err)
	}
	notYet := replied(now.Add(2*time.Second), genai.NewPartFromText("later"))
	for _, tc := range []struct {
		after *session.Event
		late  bool
	}{
		{hi, true},
		{ok, false},
		{notYet, false},
	} {
		s := relayedStep{After: tc.after.ID, AfterAt: tc.after.Timestamp}
		if got := pc.late(ctx, "c1", s); got != tc.late {
			t.Errorf("a step after %q: late %v, want %v", tc.after.Content.Parts[0].Text, got, tc.late)
		}
	}
}

// A step relayed while this device copies in the reply it belongs to waits
// for the copy, then is dropped as late: the app never hears a step after
// its reply.
func TestAStepWaitsForACatchUp(t *testing.T) {
	pc := newDevice(t, "pc")
	ctx := t.Context()
	now := time.Now().UTC()
	hi := asked(now, thinking.Message{ID: "m1", Text: "hi"})
	if err := pc.add(ctx, "c1", []*session.Event{hi}); err != nil {
		t.Fatal(err)
	}
	lock := pc.chatLock("c1")
	lock.Lock() // as a catch-up of the chat does
	took := make(chan struct{})
	go func() {
		defer close(took)
		step := relayedStep{Parts: []*genai.Part{genai.NewPartFromText("o")}, Turn: "t1", After: hi.ID, AfterAt: hi.Timestamp}
		pc.takeStep(ctx, "c1", "mac", step)
	}()
	time.Sleep(100 * time.Millisecond) // while the step waits
	if err := pc.add(ctx, "c1", []*session.Event{replied(now.Add(time.Second), genai.NewPartFromText("ok"))}); err != nil {
		t.Fatal(err)
	}
	lock.Unlock()
	<-took
	if n := pc.app.stepsOf("c1"); n != 0 {
		t.Errorf("the app heard %d steps after their reply", n)
	}
}

// A step of a turn its device said has ended, as when it was stopped, is
// dropped; one of its next turn isn't.
func TestStepsOfAnEndedTurnAreDropped(t *testing.T) {
	pc := newDevice(t, "pc")
	ctx := t.Context()
	pc.setStatus(ctx, "c1", "mac", Status{Turn: Stopped, TurnID: "t1"})
	step := func(turn string) relayedStep {
		return relayedStep{Parts: []*genai.Part{genai.NewPartFromText("o")}, Turn: turn}
	}
	pc.takeStep(ctx, "c1", "mac", step("t1"))
	if n := pc.app.stepsOf("c1"); n != 0 {
		t.Errorf("the app heard %d steps of the ended turn", n)
	}
	pc.takeStep(ctx, "c1", "mac", step("t2"))
	if n := pc.app.stepsOf("c1"); n != 1 {
		t.Errorf("the app heard %d steps of the next turn, want 1", n)
	}
}

// A message queued while a relayed step holds its chat starts its turn as
// soon as the step is told, not at the next message.
func TestATurnStartsAfterAStep(t *testing.T) {
	mac := newWaitingDevice(t, "mac")
	mac.Ready()
	ctx := t.Context()
	hold, held := make(chan struct{}), make(chan struct{})
	mac.app.mu.Lock()
	mac.app.holdSteps, mac.app.heldStep = hold, held
	mac.app.mu.Unlock()
	go mac.takeStep(ctx, "c1", "phone", relayedStep{Parts: []*genai.Part{genai.NewPartFromText("o")}, Turn: "t1"})
	<-held // the step holds c1 while the app takes it

	if _, err := mac.Send(ctx, "c1", "hi", ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // the turn tries c1 and waits
	close(hold)
	select {
	case <-mac.parrot.started:
	case <-time.After(3 * time.Second):
		t.Fatal("the turn didn't start once the step was told")
	}
	mac.parrot.reply <- struct{}{}
}
