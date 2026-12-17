package thinking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/tools"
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

func testConfig() Config {
	noTools := mcp.NewServer(&mcp.Implementation{Name: "none"}, nil)
	return Config{CompactTokens: 20000, CompactAt: 0.5, KeptEvents: 2, Steps: 5, SilenceSeconds: 60, Chats: session.InMemoryService(), Zone: time.UTC, Tools: served{noTools}}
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
	c := testConfig()
	a, err := newAgent(c, &fake{}, nil, 10000, persona)
	if err != nil {
		t.Fatal(err)
	}
	if reply, err := answer(t, a, Message{ID: "m1", Text: "hi"}); err != nil || reply != "Hello" {
		t.Fatalf("got %q, %v; want %q", reply, err, "Hello")
	}

	llm := &fake{}
	again, err := newAgent(c, llm, nil, 10000, persona)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := answer(t, again, Message{ID: "m2", Text: "and you?"}); err != nil {
		t.Fatal(err)
	}
	if llm.sent != 3 {
		t.Fatalf("sent %d contents, want 3 (history plus the new message)", llm.sent)
	}
}

// A failed turn tried again with the same message stores it once, and a
// message already answered isn't answered again.
func TestRetryGoesByMessageID(t *testing.T) {
	c := testConfig()
	llm := &fake{fail: true}
	a, err := newAgent(c, llm, nil, 10000, persona)
	if err != nil {
		t.Fatal(err)
	}
	hi := Message{ID: "m1", Text: "hi"}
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

	got, err := a.config.Chats.Get(t.Context(), &session.GetRequest{AppName: AppName, UserID: UserID, SessionID: "c1"})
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
		c := testConfig()
		c.Tools = phoneTools(t)
		a, err := newAgent(c, tc.llm, nil, 100000, persona)
		if err != nil {
			t.Fatal(err)
		}
		var streamed []string
		err = a.Answer(t.Context(), "c1", []Message{{ID: "m1", Text: "hi"}}, func(parts []*genai.Part) {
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

// A tool call is guarded against the chat's latest message.
func TestGuardHearsTheLatestMessage(t *testing.T) {
	c := testConfig()
	c.Tools = phoneTools(t)
	var said, called string
	c.Guard = func(_ context.Context, s, tool string, _ map[string]any) (map[string]any, error) {
		said, called = s, tool
		return nil, nil
	}
	a, err := newAgent(c, &teller{}, nil, 100000, persona)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := answer(t, a, Message{ID: "m1", Text: "what is on screen?"}); err != nil {
		t.Fatal(err)
	}
	if said != "what is on screen?" || called != "screen" {
		t.Errorf("guard got %q for %q; want %q for %q", said, called, "what is on screen?", "screen")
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

// A reply is stored after the last of its pieces streamed, so whoever hears
// of both shows the stored reply last.
func TestRepliesAreStoredAfterTheyStream(t *testing.T) {
	var log []string
	c := testConfig()
	c.Chats = logged{Service: c.Chats, log: &log}
	a, err := newAgent(c, &fake{}, nil, 10000, persona)
	if err != nil {
		t.Fatal(err)
	}
	err = a.Answer(t.Context(), "c1", []Message{{ID: "m1", Text: "hi"}}, func(parts []*genai.Part) {
		log = append(log, "streamed "+parts[0].Text)
	})
	want := []string{"streamed Hel", "streamed lo", "stored Hello"}
	if err != nil || !slices.Equal(log, want) {
		t.Errorf("got %q, %v; want %q", log, err, want)
	}
}

// logged is a store of chats that notes in log each reply it stores.
type logged struct {
	session.Service
	log *[]string
}

func (l logged) AppendEvent(ctx context.Context, s session.Session, e *session.Event) error {
	if e.Author == AppName && !e.Partial {
		*l.log = append(*l.log, "stored "+e.Content.Parts[0].Text)
	}
	return l.Service.AppendEvent(ctx, s, e)
}

// A reply stopped as it is written keeps its text so far, marked as
// stopped, without its thoughts; a turn cut short otherwise, as when the
// app closes, keeps nothing more.
func TestAStoppedReplyKeepsItsText(t *testing.T) {
	for _, tc := range []struct {
		cause error
		want  string // the text kept, "" for none
	}{
		{ErrStopped, "Hello"},
		{context.Canceled, ""},
	} {
		c := testConfig()
		a, err := newAgent(c, writer{}, nil, 10000, persona)
		if err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancelCause(t.Context())
		err = a.Answer(ctx, "c1", []Message{{ID: "m1", Text: "hi"}}, func(parts []*genai.Part) {
			if parts[0].Text == "lo" {
				stop(tc.cause)
			}
		})
		if !errors.Is(err, tc.cause) {
			t.Errorf("stopped with %v, Answer gave %v", tc.cause, err)
		}
		events, _ := a.events(t.Context(), "c1")
		last := events[len(events)-1]
		kept := ""
		if last.Author == AppName {
			kept = last.Content.Parts[0].Text
		}
		if kept != tc.want || Stopped(last) != (tc.want != "") {
			t.Errorf("stopped with %v, the chat ends with %q, stopped %v; want %q", tc.cause, kept, Stopped(last), tc.want)
		}
	}
}

// writer thinks, writes "Hel", "lo", and then is still writing when it is
// stopped.
type writer struct{}

func (writer) Name() string { return "writer" }

func (writer) GenerateContent(ctx context.Context, _ *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		thought := &genai.Content{Role: genai.RoleModel, Parts: []*genai.Part{{Text: "Hm.", Thought: true}}}
		if !yield(&model.LLMResponse{Content: thought, Partial: true}, nil) {
			return
		}
		for _, piece := range []string{"Hel", "lo"} {
			if !yield(&model.LLMResponse{Content: genai.NewContentFromText(piece, genai.RoleModel), Partial: true}, nil) {
				return
			}
		}
		<-ctx.Done()
		yield(nil, context.Cause(ctx))
	}
}

// A stop that comes just as a reply is stored, before Answer hears of it,
// finds the turn answered: the reply is stored once, not again as stopped.
func TestAStopAsTheReplyIsStored(t *testing.T) {
	ctx, stop := context.WithCancelCause(t.Context())
	c := testConfig()
	c.Chats = stopOnReply{Service: c.Chats, stop: stop}
	a, err := newAgent(c, &fake{}, nil, 10000, persona)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Answer(ctx, "c1", []Message{{ID: "m1", Text: "hi"}}, func([]*genai.Part) {}); err != nil {
		t.Errorf("Answer gave %v for a turn that answered", err)
	}
	events, _ := a.events(t.Context(), "c1")
	var replies []string
	for _, e := range events {
		if e.Author == AppName {
			replies = append(replies, fmt.Sprintf("%s stopped=%v", e.Content.Parts[0].Text, Stopped(e)))
		}
	}
	if want := []string{"Hello stopped=false"}; !slices.Equal(replies, want) {
		t.Errorf("the chat holds the replies %q, want %q", replies, want)
	}
}

// stopOnReply is a store of chats that stops the turn right after it
// stores a reply, before the reply reaches Answer.
type stopOnReply struct {
	session.Service
	stop context.CancelCauseFunc
}

func (s stopOnReply) AppendEvent(ctx context.Context, chat session.Session, e *session.Event) error {
	err := s.Service.AppendEvent(ctx, chat, e)
	if e.Author == AppName && !e.Partial {
		s.stop(ErrStopped)
	}
	return err
}

// configs answers like fake and records each request's config: its reply
// limit in tokens, and the rest, with the system prompt and tools, in sent.
type configs struct {
	fake
	sent   []string
	tokens []int32
}

func (c *configs) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	rest := *req.Config
	c.tokens = append(c.tokens, rest.MaxOutputTokens)
	rest.MaxOutputTokens = 0
	config, _ := json.Marshal(&rest)
	c.sent = append(c.sent, string(config))
	return c.fake.GenerateContent(ctx, req, stream)
}

// Warm sends the same system prompt and tools as a first question, so the
// model can reuse them. It asks for one token where a question keeps its own
// reply limit, and it keeps no chat.
func TestWarmSendsWhatAQuestionStartsWith(t *testing.T) {
	c := testConfig()
	c.Tools = phoneTools(t)
	llm := &configs{}
	a, err := newAgent(c, llm, &genai.GenerateContentConfig{MaxOutputTokens: 1024}, 100000, personaSmall)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Warm(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := answer(t, a, Message{ID: "m1", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if len(llm.sent) != 2 || llm.sent[0] != llm.sent[1] || !strings.Contains(llm.sent[0], `"functionDeclarations"`) {
		t.Fatalf("warming and asking sent %d requests that differ before the chat: %q", len(llm.sent), llm.sent)
	}
	if !slices.Equal(llm.tokens, []int32{1, 1024}) {
		t.Fatalf("warming and asking let the model write %v tokens, want [1 1024]", llm.tokens)
	}
	chats, err := c.Chats.List(t.Context(), &session.ListRequest{AppName: AppName, UserID: UserID})
	if err != nil || len(chats.Sessions) != 1 {
		t.Fatalf("%d chats kept, %v; want only the one asked in", len(chats.Sessions), err)
	}
}

// The model's calls in one response finish in the order it gave them, though
// the first is the slowest.
func TestCallsRunInTheModelsOrder(t *testing.T) {
	var done []int
	server := mcp.NewServer(&mcp.Implementation{Name: "pc"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "tap"}, func(_ context.Context, _ *mcp.CallToolRequest, in struct{ N int }) (*mcp.CallToolResult, any, error) {
		time.Sleep(time.Duration(8-in.N) * 5 * time.Millisecond)
		done = append(done, in.N)
		return nil, nil, nil
	})
	c := testConfig()
	c.Tools = served{server}
	a, err := newAgent(c, &tapper{}, nil, 100000, persona)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := answer(t, a, Message{ID: "m1", Text: "draw a house"}); err != nil {
		t.Fatal(err)
	}
	if want := []int{0, 1, 2, 3, 4, 5, 6, 7}; !slices.Equal(done, want) {
		t.Errorf("taps finished in %v; want %v", done, want)
	}
}

// tapper calls tap eight times in one response, then answers.
type tapper struct{ calls int }

func (t *tapper) Name() string { return "tapper" }

func (t *tapper) GenerateContent(context.Context, *model.LLMRequest, bool) iter.Seq2[*model.LLMResponse, error] {
	t.calls++
	if t.calls > 1 {
		return func(yield func(*model.LLMResponse, error) bool) {
			yield(&model.LLMResponse{Content: genai.NewContentFromText("Done.", genai.RoleModel), TurnComplete: true}, nil)
		}
	}
	taps := &genai.Content{Role: genai.RoleModel}
	for n := range 8 {
		taps.Parts = append(taps.Parts, &genai.Part{FunctionCall: &genai.FunctionCall{ID: fmt.Sprint("tap", n), Name: "tap", Args: map[string]any{"N": n}}})
	}
	return func(yield func(*model.LLMResponse, error) bool) {
		yield(&model.LLMResponse{Content: taps, TurnComplete: true}, nil)
	}
}

// A turn stopped while a tool runs answers the tool's call as interrupted,
// so the chat holds no call without an answer.
func TestAStopClosesTheOpenCall(t *testing.T) {
	ctx, stop := context.WithCancelCause(t.Context())
	c := testConfig()
	phone, err := tools.Server(tools.Device{
		Platform: network.Android,
		AppTools: []string{"screen"},
		RunOnApp: func(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
			stop(ErrStopped)
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	c.Tools, c.Pictures = phone, t.TempDir()
	a, err := newAgent(c, &looker{}, nil, 100000, persona)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Answer(ctx, "c1", []Message{{ID: "m1", Text: "look"}}, func([]*genai.Part) {}); !errors.Is(err, ErrStopped) {
		t.Fatalf("Answer gave %v", err)
	}
	events, _ := a.events(t.Context(), "c1")
	if open := openCalls(events); len(open) > 0 {
		t.Fatalf("the call %+v stays open", open[0].call)
	}
	last := events[len(events)-1]
	if last.ID != DerivedID("look/interrupted") || last.Content.Parts[0].FunctionResponse.Response["error"] != "interrupted" {
		t.Errorf("the chat ends with %+v", last.Content.Parts[0])
	}
}

// A turn cut short mid-tool, as when the app was killed, isn't run again by
// itself: its open call is answered as interrupted, and the model isn't
// asked again until a new message comes.
func TestACutTurnDoesntRunAgain(t *testing.T) {
	c := testConfig()
	c.Pictures = t.TempDir()
	llm := &looker{}
	a, err := newAgent(c, llm, nil, 100000, persona)
	if err != nil {
		t.Fatal(err)
	}
	m := Message{ID: "m1", Text: "look"}
	call := &session.Event{ID: "e2", InvocationID: "i1", Author: AppName, Timestamp: time.Now(), LLMResponse: model.LLMResponse{
		Content: &genai.Content{Role: genai.RoleModel, Parts: []*genai.Part{{FunctionCall: &genai.FunctionCall{ID: "look", Name: "screen"}}}},
	}}
	got, _ := c.Chats.Create(t.Context(), &session.CreateRequest{AppName: AppName, UserID: UserID, SessionID: "c1"})
	said := &session.Event{ID: "e1", InvocationID: "i1", Author: "user", Timestamp: time.Now(), LLMResponse: model.LLMResponse{Content: Content(time.Now(), []Message{m})}}
	for _, e := range []*session.Event{said, call} {
		if err := c.Chats.AppendEvent(t.Context(), got.Session, e); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Answer(t.Context(), "c1", []Message{m}, func([]*genai.Part) {}); !errors.Is(err, ErrStopped) {
		t.Errorf("Answer gave %v", err)
	}
	events, _ := a.events(t.Context(), "c1")
	if llm.calls != 0 || len(events) != 3 || events[2].InvocationID != "i1" {
		t.Errorf("the model was asked %d times; the chat holds %d events", llm.calls, len(events))
	}
}
