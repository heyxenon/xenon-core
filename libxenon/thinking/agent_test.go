package thinking

import (
	"context"
	"errors"
	"iter"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/session/database"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon/libxenon/internal/sqlite"
)

// fake streams "Hel", "lo", then the full "Hello", like a real model, or
// fails while fail is set. sent is the number of contents in the last request.
type fake struct {
	fail bool
	sent int
}

func (f *fake) Name() string { return "fake" }

func (f *fake) GenerateContent(_ context.Context, req *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	f.sent = len(req.Contents)
	return func(yield func(*model.LLMResponse, error) bool) {
		if f.fail {
			yield(nil, errors.New("no answer"))
			return
		}
		for _, piece := range []string{"Hel", "lo"} {
			if !yield(&model.LLMResponse{Content: genai.NewContentFromText(piece, genai.RoleModel), Partial: true}, nil) {
				return
			}
		}
		yield(&model.LLMResponse{Content: genai.NewContentFromText("Hello", genai.RoleModel), TurnComplete: true}, nil)
	}
}

func testConfig(t *testing.T) Config {
	noTools := mcp.NewServer(&mcp.Implementation{Name: "none"}, nil)
	return Config{CompactTokens: 5000, CompactAt: 0.5, KeptEvents: 2, Steps: 5, SilenceSeconds: 60, Dir: t.TempDir(), Zone: time.UTC, Tools: served{noTools}}
}

// served reaches a server's tools in memory, on a new connection each time.
type served struct{ server *mcp.Server }

func (s served) Connect(ctx context.Context) (mcp.Connection, error) {
	client, server := mcp.NewInMemoryTransports()
	if _, err := s.server.Connect(ctx, server, nil); err != nil {
		return nil, err
	}
	return client.Connect(ctx)
}

// answer has the agent answer m in chat c1 and returns the reply's text.
func answer(t *testing.T, a *Agent, m Message) (string, error) {
	var reply strings.Builder
	err := a.Answer(t.Context(), "c1", []Message{m}, func(parts []*genai.Part) {
		for _, p := range parts {
			reply.WriteString(p.Text)
		}
	})
	return reply.String(), err
}

func TestChatSurvivesRestart(t *testing.T) {
	c := testConfig(t)
	a, err := newAgent(c, &fake{}, nil, 10000, persona)
	if err != nil {
		t.Fatal(err)
	}
	if reply, err := answer(t, a, Message{"m1", "hi"}); err != nil || reply != "Hello" {
		t.Fatalf("got %q, %v; want %q", reply, err, "Hello")
	}

	llm := &fake{}
	again, err := newAgent(c, llm, nil, 10000, persona)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := answer(t, again, Message{"m2", "and you?"}); err != nil {
		t.Fatal(err)
	}
	if llm.sent != 3 {
		t.Fatalf("sent %d contents, want 3 (history plus the new message)", llm.sent)
	}
}

// A failed turn tried again with the same message stores it once, and a
// message already answered isn't answered again.
func TestRetryGoesByMessageID(t *testing.T) {
	c := testConfig(t)
	llm := &fake{fail: true}
	a, err := newAgent(c, llm, nil, 10000, persona)
	if err != nil {
		t.Fatal(err)
	}
	hi := Message{"m1", "hi"}
	if _, err := answer(t, a, hi); err == nil {
		t.Fatal("expected an error")
	}
	llm.fail = false
	if reply, err := answer(t, a, hi); err != nil || reply != "Hello" {
		t.Fatalf("the retry got %q, %v", reply, err)
	}
	if llm.sent != 1 {
		t.Fatalf("sent %d contents, want 1", llm.sent)
	}
	if reply, err := answer(t, a, hi); err != nil || reply != "" {
		t.Fatalf("answering it again got %q, %v; want nothing", reply, err)
	}

	got, err := a.chats.Get(t.Context(), &session.GetRequest{AppName: appName, UserID: userID, SessionID: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for e := range got.Session.Events().All() {
		if e.Author == "user" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("chat has %d user messages, want 1", n)
	}
}

// chats.db makes a second writer wait up to 5 seconds, and keeps events in the
// order of their times within one second.
func TestChatsDBSettings(t *testing.T) {
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "chats.db"))
	if err != nil {
		t.Fatal(err)
	}
	var wait int
	if err := db.Raw("PRAGMA busy_timeout").Scan(&wait).Error; err != nil || wait != 5000 {
		t.Errorf("busy_timeout is %d, %v", wait, err)
	}

	chats, err := database.NewSessionServiceFromDB(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.AutoMigrate(chats); err != nil {
		t.Fatal(err)
	}
	made, err := chats.Create(t.Context(), &session.CreateRequest{AppName: appName, UserID: userID, SessionID: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	second := time.Date(2026, 11, 25, 8, 44, 22, 0, time.UTC)
	for _, ms := range []int{150, 0, 100} {
		at := second.Add(time.Duration(ms) * time.Millisecond)
		e := session.NewEvent(t.Context(), "")
		e.Author, e.Timestamp, e.Content = appName, at, genai.NewContentFromText(at.Format(".000"), genai.RoleModel)
		if err := chats.AppendEvent(t.Context(), made.Session, e); err != nil {
			t.Fatal(err)
		}
	}
	got, err := chats.Get(t.Context(), &session.GetRequest{AppName: appName, UserID: userID, SessionID: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for e := range got.Session.Events().All() {
		order = append(order, e.Content.Parts[0].Text)
	}
	if want := []string{".000", ".100", ".150"}; !slices.Equal(order, want) {
		t.Errorf("the events come in the order %q, want %q", order, want)
	}
}

func TestToolsFor(t *testing.T) {
	c := Config{EssentialWindow: 8192, StandardWindow: 32768, EssentialTools: []string{"tap"}, StandardTools: []string{"tap", "scroll"}}
	for _, tc := range []struct {
		window int
		want   []string
	}{
		{8192, c.EssentialTools},
		{8193, c.StandardTools},
		{32768, c.StandardTools},
		{32769, nil},
	} {
		if got := c.toolsFor(tc.window); !slices.Equal(got, tc.want) {
			t.Errorf("a %d window gets %v, want %v", tc.window, got, tc.want)
		}
	}
}

// Only a reply's text and thoughts stream, piece by piece; a tool call
// doesn't, even when the model streams it, as the chat stores it with the
// reply.
func TestOnlyTextStreams(t *testing.T) {
	for _, tc := range []struct {
		name string
		llm  model.LLM
		want []string
	}{
		{"a reply in pieces", &fake{}, []string{"Hel", "lo"}},
		{"a tool call in a piece", &teller{}, []string{"Let me look."}},
	} {
		c := testConfig(t)
		c.Tools = served{phoneTools(t)}
		a, err := newAgent(c, tc.llm, nil, 100000, persona)
		if err != nil {
			t.Fatal(err)
		}
		var streamed []string
		err = a.Answer(t.Context(), "c1", []Message{{"m1", "hi"}}, func(parts []*genai.Part) {
			for _, p := range parts {
				if p.FunctionCall != nil {
					streamed = append(streamed, "call "+p.FunctionCall.Name)
				} else {
					streamed = append(streamed, p.Text)
				}
			}
		})
		if err != nil || !slices.Equal(streamed, tc.want) {
			t.Errorf("%s streamed %q, %v; want %q", tc.name, streamed, err, tc.want)
		}
	}
}

// teller streams a sentence and a call to screen in one piece, then gives
// them whole; once it has the screen, it answers.
type teller struct{ calls int }

func (t *teller) Name() string { return "teller" }

func (t *teller) GenerateContent(context.Context, *model.LLMRequest, bool) iter.Seq2[*model.LLMResponse, error] {
	t.calls++
	looking := &genai.Content{Role: genai.RoleModel, Parts: []*genai.Part{
		genai.NewPartFromText("Let me look."),
		{FunctionCall: &genai.FunctionCall{ID: "look", Name: "screen", Args: map[string]any{}}},
	}}
	return func(yield func(*model.LLMResponse, error) bool) {
		if t.calls > 1 {
			yield(&model.LLMResponse{Content: genai.NewContentFromText("A clock.", genai.RoleModel), TurnComplete: true}, nil)
			return
		}
		if yield(&model.LLMResponse{Content: looking, Partial: true}, nil) {
			yield(&model.LLMResponse{Content: looking, TurnComplete: true}, nil)
		}
	}
}
