package chats

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

// open opens chats in a new folder, as the device "mac" with no model, and
// keeps the topics they tell the app in told.
func open(t *testing.T) (*Chats, *[]string) {
	return openIn(t, t.TempDir())
}

func openIn(t *testing.T, dir string) (*Chats, *[]string) {
	var mu sync.Mutex
	var told []string
	c, err := Open(Config{
		Dir:      dir,
		Device:   func() string { return "mac" },
		Agent:    func() (Agent, error) { return nil, errors.New("no model") },
		Wake:     func(context.Context, string) {},
		Answerer: func() string { return "" },
		Tell: func(topic string, _ any) {
			mu.Lock()
			defer mu.Unlock()
			told = append(told, topic)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, &told
}

// store stores events in chat through s, as the agent does.
func store(t *testing.T, s session.Service, chat string, events ...*session.Event) {
	if err := storeIn(t.Context(), s, chat, events...); err != nil {
		t.Fatal(err)
	}
}

func storeIn(ctx context.Context, s session.Service, chat string, events ...*session.Event) error {
	got, err := s.Get(ctx, &session.GetRequest{AppName: thinking.AppName, UserID: thinking.UserID, SessionID: chat})
	var held session.Session
	if err == nil {
		held = got.Session
	} else {
		made, err := s.Create(ctx, &session.CreateRequest{AppName: thinking.AppName, UserID: thinking.UserID, SessionID: chat})
		if err != nil {
			return err
		}
		held = made.Session
	}
	for _, e := range events {
		if err := s.AppendEvent(ctx, held, e); err != nil {
			return err
		}
	}
	return nil
}

func asked(at time.Time, messages ...thinking.Message) *session.Event {
	e := session.NewEvent(context.Background(), "")
	e.Author, e.Timestamp, e.Content = "user", at, thinking.Content(at, messages)
	return e
}

func replied(at time.Time, parts ...*genai.Part) *session.Event {
	e := session.NewEvent(context.Background(), "")
	e.Author, e.Timestamp, e.Content = thinking.AppName, at, genai.NewContentFromParts(parts, genai.RoleModel)
	return e
}

// Events are stored in the order they come, even when one comes with a
// time before the chat's last event's, or written in another zone.
func TestTimesRise(t *testing.T) {
	c, _ := open(t)
	now := time.Now()
	india := time.FixedZone("IST", 5*60*60+30*60)
	store(t, c.Service(), "c1",
		asked(now.In(india), thinking.Message{ID: "m1", Text: "hi"}),
		replied(now.Add(-time.Second), genai.NewPartFromText("Hello")),
		replied(now.Add(time.Minute).UTC(), genai.NewPartFromText("Anything else?")))

	s, err := c.get(t.Context(), "c1", 0)
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for e := range s.Events().All() {
		said = append(said, e.Content.Parts[len(e.Content.Parts)-1].Text)
		if deviceOf(e) != "mac" {
			t.Errorf("%q was stored by %q, not mac", said[len(said)-1], deviceOf(e))
		}
	}
	if want := []string{"hi", "Hello", "Anything else?"}; !slices.Equal(said, want) {
		t.Errorf("the chat holds %q, want %q", said, want)
	}
}

// Two turns that ran at once, as on two devices a network cut kept apart,
// read one after the other, each whole, by when they started.
func TestTurnsDontInterleave(t *testing.T) {
	c, _ := open(t)
	now := time.Now()
	var events []*session.Event
	for i, said := range []string{"a1", "b1", "a2", "b2"} {
		e := replied(now.Add(time.Duration(i)*time.Second), genai.NewPartFromText(said))
		e.InvocationID = said[:1]
		events = append(events, e)
	}
	if _, err := c.copyIn(t.Context(), "c1", events); err != nil {
		t.Fatal(err)
	}
	s, err := c.get(t.Context(), "c1", 0)
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for e := range s.Events().All() {
		said = append(said, e.Content.Parts[0].Text)
	}
	if want := []string{"a1", "a2", "b1", "b2"}; !slices.Equal(said, want) {
		t.Errorf("the chat reads %q, want %q", said, want)
	}
}

// A chat is named by its first message, lists and shows what the person
// said and what xenon wrote and called, with text written beside a call as
// a thought, and can be renamed and deleted.
func TestListHistoryRenameDelete(t *testing.T) {
	c, told := open(t)
	now := time.Now()
	lights := &genai.FunctionCall{Name: "use_device", Args: map[string]any{"device": "tv"}}
	store(t, c.Service(), "c1",
		asked(now, thinking.Message{ID: "m1", Text: "Turn on the lights\nin the hall"}),
		replied(now, &genai.Part{Text: "Looking", Thought: true}, genai.NewPartFromText("Should I? Yes."), &genai.Part{FunctionCall: lights, ThoughtSignature: []byte{1}}),
		replied(now, &genai.Part{FunctionResponse: &genai.FunctionResponse{Name: "use_device"}}),
		replied(now, genai.NewPartFromText("Done.")))

	list, err := c.List(t.Context())
	if err != nil || len(list) != 1 || list[0].Title != "Turn on the lights" {
		t.Fatalf("listed %+v, %v", list, err)
	}
	lists := 0
	for _, topic := range *told {
		if topic == "chats" {
			lists++
		}
	}
	if lists != 1 {
		t.Errorf("the app was told %v, the new chat %d times, not once", *told, lists)
	}

	history, err := c.History(t.Context(), "c1")
	if err != nil {
		t.Fatal(err)
	}
	var shownText []string
	for _, m := range history {
		for _, p := range m.Parts {
			switch {
			case p.FunctionCall != nil:
				shownText = append(shownText, m.Author+" calls "+p.FunctionCall.Name)
			case p.ThoughtSignature != nil:
				t.Errorf("%s's part kept its thought signature", m.Author)
			case p.Thought:
				shownText = append(shownText, m.Author+" thinks: "+p.Text)
			default:
				shownText = append(shownText, m.Author+": "+p.Text)
			}
		}
	}
	want := []string{"user: Turn on the lights\nin the hall", "xenon thinks: Looking", "xenon thinks: Should I? Yes.", "xenon calls use_device", "xenon: Done."}
	if !slices.Equal(shownText, want) {
		t.Errorf("history shows %q, want %q", shownText, want)
	}

	if err := c.Rename(t.Context(), "c1", "Lights"); err != nil {
		t.Fatal(err)
	}
	if list, _ := c.List(t.Context()); list[0].Title != "Lights" {
		t.Errorf("renamed, it lists as %q", list[0].Title)
	}
	if err := c.Delete(t.Context(), "c1"); err != nil {
		t.Fatal(err)
	}
	if list, _ := c.List(t.Context()); len(list) != 0 {
		t.Errorf("deleted, it still lists %+v", list)
	}
	if err := c.Rename(t.Context(), "c1", "Gone"); err == nil {
		t.Error("a deleted chat was renamed")
	}
}

// A reply that was stopped shows as stopped, with what it had written.
func TestAStoppedReplyShowsAsStopped(t *testing.T) {
	c, _ := open(t)
	now := time.Now()
	cut := replied(now, genai.NewPartFromText("Hel"))
	thinking.MarkStopped(cut)
	store(t, c.Service(), "c1", asked(now, thinking.Message{ID: "m1", Text: "hi"}), cut)
	history, err := c.History(t.Context(), "c1")
	if err != nil || len(history) != 2 {
		t.Fatalf("history is %+v, %v", history, err)
	}
	if said := history[0]; said.Stopped {
		t.Errorf("what the person said shows as stopped")
	}
	if reply := history[1]; !reply.Stopped || reply.Parts[0].Text != "Hel" {
		t.Errorf("the stopped reply shows as %+v", reply)
	}
}
