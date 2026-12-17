package chats

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
	"tailscale.com/tstest/integration/testcontrol"

	"github.com/heyxenon/xenon-core/libxenon/internal/nettest"
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

const testPort = 8790

// device is a device of a network run inside the test, whose chats a
// parrot answers.
type device struct {
	*Chats
	name     string
	app      *app
	parrot   *parrot
	node     *network.Node // nil until it joins
	answerer atomic.Value  // the device that answers for it, or ""
	noModel  atomic.Bool   // its parrot is put away
}

// thinkOn has answerer answer for d, which keeps no model of its own.
func (d *device) thinkOn(answerer string) {
	d.noModel.Store(true)
	d.answerer.Store(answerer)
}

// app keeps what a device's chats told it.
type app struct {
	mu    sync.Mutex
	steps map[string]int      // the steps told of each chat
	turns map[string]string   // the last turn told of each chat, as "device state"
	told  map[string][]string // each chat's steps and xenon's entries, as "step 1" and "entry 1", in the order told
	queue map[string][]Queued // the last queue told of each chat
}

func (a *app) tell(topic string, v any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch topic {
	case "step":
		s := v.(step)
		a.steps[s.Chat]++
		a.told[s.Chat] = append(a.told[s.Chat], "step "+s.Parts[0].Text)
	case "history":
		h := v.(historyNews)
		for _, e := range h.Entries {
			if e.Author == thinking.AppName {
				a.told[h.Chat] = append(a.told[h.Chat], "entry "+e.Parts[0].Text)
			}
		}
	case "turn":
		t := v.(turnNews)
		a.turns[t.Chat] = t.Device + " " + string(t.State)
	case "queue":
		q := v.(queueNews)
		a.queue[q.Chat] = q.Queue
	}
}

func (a *app) toldOf(chat string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.told[chat])
}

func (a *app) turnOf(chat string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.turns[chat]
}

func (a *app) queueOf(chat string) []Queued {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.queue[chat]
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
// answerer when it names one.
func openDevice(t *testing.T, name string, p *parrot, answerer string) *device {
	d := &device{name: name, app: &app{steps: map[string]int{}, turns: map[string]string{}, told: map[string][]string{}, queue: map[string][]Queued{}}, parrot: p}
	d.answerer.Store(answerer)
	c, err := Open(Config{
		Dir:    t.TempDir(),
		Device: func() string { return d.name },
		Agent: func() (Agent, error) {
			if d.noModel.Load() {
				return nil, &words.Word{Key: "model.nothing_answers"}
			}
			return p, nil
		},
		Answerer: func() string { return d.answerer.Load().(string) },
		Tell:     d.app.tell,
		Wake:     func(context.Context, string) {},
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
	d.Join(context.Background(), node)
	routes := http.NewServeMux()
	node.Routes(routes)
	d.Routes(routes)
	if err := node.Serve(routes); err != nil {
		t.Fatal(err)
	}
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
	eventually(t, "mac links to the others", func() bool { return len(mac.node.Linked()) == 2 })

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

// A device that had a chat keeps its title once the chat is deleted, while
// one that only heard of the deletion has none; were their copies told
// apart, each would tell the other of the chat without end.
func TestDeletedCopiesAreAlike(t *testing.T) {
	titled := Summary{Chat: "c1", Title: "Lights", TitledAt: time.Now(), Deleted: true}
	heard := Summary{Chat: "c1", Deleted: true}
	if !titled.same(heard) || !heard.same(titled) {
		t.Error("two deleted copies of a chat differ")
	}
	kept := titled
	kept.Deleted = false
	if kept.same(heard) || heard.same(kept) {
		t.Error("a deleted copy is like a kept one")
	}
}

// A chat that two devices wrote apart, while one was off the network,
// merges once they meet: both hold every turn, by when each started, and
// nothing splits off or goes.
func TestChatsWrittenApartMerge(t *testing.T) {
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

	pc.join(t, control)
	want := []string{"hi", "ok", "from the mac", "ok", "from the pc", "ok"}
	for _, d := range []*device{mac, pc} {
		eventually(t, d.name+" holds both turns", func() bool { return slices.Equal(d.said(chat), want) })
		if list, _ := d.List(t.Context()); len(list) != 1 {
			t.Errorf("%s lists %d chats", d.name, len(list))
		}
	}
}

// A copy that lost an event, as to a damaged database, gets it back from a
// peer that holds it, and two copies with as many events but not the same
// ones each end with all of them.
func TestALostEventComesBack(t *testing.T) {
	control := nettest.Control(t)
	mac, pc := newDevice(t, "mac"), newDevice(t, "pc")
	mac.join(t, control)
	pc.join(t, control)
	sent, err := mac.Send(t.Context(), "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	want := []string{"hi", "ok"}
	eventually(t, "pc holds the chat", func() bool { return slices.Equal(pc.said(chat), want) })

	if err := pc.db.Exec("DELETE FROM events WHERE id = ?", eventAt(t, pc, chat, 0)).Error; err != nil {
		t.Fatal(err)
	}
	mac.tellPeers(chat)
	eventually(t, "pc gets the lost event back", func() bool { return slices.Equal(pc.said(chat), want) })

	// As many events of each writer on both, but not the same ones: both end with all of them.
	if err := pc.db.Exec("UPDATE events SET id = 'other' WHERE id = ?", eventAt(t, pc, chat, 0)).Error; err != nil {
		t.Fatal(err)
	}
	mac.tellPeers(chat)
	pc.tellPeers(chat)
	for _, d := range []*device{mac, pc} {
		eventually(t, d.name+" holds both", func() bool {
			events, _ := d.eventsSince(t.Context(), chat, time.Time{})
			return len(events) == 3
		})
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
	if err := to.add(t.Context(), nil, "", chat, copied); err != nil {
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
	if err := pc.add(ctx, nil, "", sent.Chat, []*session.Event{replied(time.Now().UTC(), genai.NewPartFromText("from the pc"))}); err != nil {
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

// talker replies to a message with many short entries in a row, each one
// after its step.
type talker struct{ chats *Chats }

const talks = 20

func (a talker) Answer(ctx context.Context, chat string, messages []thinking.Message, onParts func([]*genai.Part)) error {
	if err := storeIn(ctx, a.chats.Service(), chat, asked(time.Now(), messages...)); err != nil {
		return err
	}
	for i := range talks {
		text := strconv.Itoa(i)
		onParts([]*genai.Part{genai.NewPartFromText(text)})
		if err := storeIn(ctx, a.chats.Service(), chat, replied(time.Now(), genai.NewPartFromText(text))); err != nil {
			return err
		}
	}
	return nil
}

// Another device hears each step of a reply before the reply's entry, and
// none after it, though entries follow their steps closely.
func TestStepsComeBeforeTheirEntry(t *testing.T) {
	control := nettest.Control(t)
	mac, phone := newDevice(t, "mac"), newDevice(t, "phone")
	mac.config.Agent = func() (Agent, error) { return talker{mac.Chats}, nil }
	mac.join(t, control)
	phone.join(t, control)
	eventually(t, "the mac links to the phone", func() bool { return len(mac.node.Linked()) == 1 })

	sent, err := mac.Send(t.Context(), "", "talk", "")
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the phone holds every entry", func() bool { return len(phone.said(sent.Chat)) == 1+talks })
	told := phone.app.toldOf(sent.Chat)
	for i := range talks {
		step := slices.Index(told, "step "+strconv.Itoa(i))
		entry := slices.Index(told, "entry "+strconv.Itoa(i))
		if step < 0 || step > entry {
			t.Fatalf("the phone heard %q", told)
		}
	}
}

// Copies an older xenon made of a chat's events as it split the chat go
// once the events they copy come back by the union, and so do copies of
// those copies: the model would see each tool call twice.
func TestForkCopiesGoWhenTheirEventsComeBack(t *testing.T) {
	mac, pc := newDevice(t, "mac"), newDevice(t, "pc")
	mac.Ready()
	ctx := t.Context()
	sent, err := mac.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	eventually(t, "the mac answers", func() bool { return len(mac.said(chat)) == 2 })
	events, err := mac.eventsSince(ctx, chat, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	said, reply := events[0], events[1]
	copied := *reply
	copied.ID, copied.Timestamp = thinking.DerivedID(chat+"/"+reply.ID), reply.Timestamp.Add(time.Second)
	again := copied
	again.ID, again.Timestamp = thinking.DerivedID(chat+"/"+copied.ID), copied.Timestamp.Add(time.Second)
	if err := pc.add(ctx, nil, "", chat, []*session.Event{said, &copied, &again}); err != nil {
		t.Fatal(err)
	}
	if err := pc.add(ctx, nil, "", chat, []*session.Event{reply}); err != nil {
		t.Fatal(err)
	}
	held, _ := pc.eventsSince(ctx, chat, time.Time{})
	var ids []string
	for _, e := range held {
		ids = append(ids, e.ID)
	}
	if want := []string{said.ID, reply.ID}; !slices.Equal(ids, want) {
		t.Errorf("the chat holds %v, not %v", ids, want)
	}
}

// Events merged into a chat after a compaction was made, whose times fall
// in its range, still reach the model: the compaction leaves them out.
func TestACompactionLeavesOutMergedEvents(t *testing.T) {
	mac := newDevice(t, "mac")
	mac.Ready()
	ctx := t.Context()
	sent, err := mac.Send(ctx, "", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := sent.Chat
	eventually(t, "the mac answers", func() bool { return len(mac.said(chat)) == 2 })
	events, err := mac.eventsSince(ctx, chat, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	first, last := events[0], events[len(events)-1]
	got, err := mac.Service().Get(ctx, &session.GetRequest{AppName: thinking.AppName, UserID: thinking.UserID, SessionID: chat})
	if err != nil {
		t.Fatal(err)
	}
	summary := session.NewEvent(ctx, "")
	summary.Author = "user"
	summary.Actions.Compaction = &session.EventCompaction{StartTimestamp: first.Timestamp, EndTimestamp: last.Timestamp,
		CompactedContent: genai.NewContentFromText("they said hi", genai.RoleModel)}
	if err := mac.Service().AppendEvent(ctx, got.Session, summary); err != nil {
		t.Fatal(err)
	}
	merged := *last
	merged.ID, merged.InvocationID = "merged", "elsewhere"
	merged.Timestamp = first.Timestamp.Add(last.Timestamp.Sub(first.Timestamp) / 2)
	if err := mac.add(ctx, nil, "", chat, []*session.Event{&merged}); err != nil {
		t.Fatal(err)
	}

	got, err = mac.Service().Get(ctx, &session.GetRequest{AppName: thinking.AppName, UserID: thinking.UserID, SessionID: chat})
	if err != nil {
		t.Fatal(err)
	}
	for e := range got.Session.Events().All() {
		if c := e.Actions.Compaction; c != nil {
			want := []session.EventRef{{InvocationID: "elsewhere", Timestamp: merged.Timestamp}}
			if len(c.ExcludedEvents) != 1 || c.ExcludedEvents[0].InvocationID != "elsewhere" || !c.ExcludedEvents[0].Timestamp.Equal(merged.Timestamp) {
				t.Errorf("the compaction leaves out %+v, not %+v", c.ExcludedEvents, want)
			}
		}
	}

	// A later compaction over the same time takes the first on: it covers
	// the merged event, and lists only that.
	again := session.NewEvent(ctx, "")
	again.Author = "user"
	again.Actions.Compaction = &session.EventCompaction{StartTimestamp: first.Timestamp, EndTimestamp: last.Timestamp,
		CompactedContent: genai.NewContentFromText("they said hi twice", genai.RoleModel)}
	if err := mac.Service().AppendEvent(ctx, got.Session, again); err != nil {
		t.Fatal(err)
	}
	got, err = mac.Service().Get(ctx, &session.GetRequest{AppName: thinking.AppName, UserID: thinking.UserID, SessionID: chat})
	if err != nil {
		t.Fatal(err)
	}
	for e := range got.Session.Events().All() {
		if e.ID == again.ID {
			if covers := e.CustomMetadata["covers"]; !reflect.DeepEqual(covers, []any{"merged"}) {
				t.Errorf("the later compaction lists %v", covers)
			}
			if left := e.Actions.Compaction.ExcludedEvents; len(left) > 0 {
				t.Errorf("the later compaction leaves out %+v", left)
			}
		}
	}
}
