// Package thinking runs the assistant: chats answered by one model through ADK.
package thinking

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base32"
	"errors"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/platform"
	"google.golang.org/adk/v2/plugin"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/session/compaction"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/mcptoolset"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

// AppName and UserID are what ADK files the chats under, the app and the
// one person whose network it is, and AppName also authors xenon's replies.
const (
	AppName = "xenon"
	UserID  = "user"
)

var (
	//go:embed persona.md
	persona string
	//go:embed persona-small.md
	personaSmall string // for local models
)

// ErrStopped is the cause to cancel a turn's context with when a person
// stops it: unlike any other cause, it keeps the reply's text so far as a
// stopped reply, and Answer returns it, wrapped if that text wasn't kept.
var ErrStopped = errors.New("stopped")

// Agent answers messages with one model and keeps the chats in Config.Chats.
type Agent struct {
	config     Config
	runner     *runner.Runner
	xenon      agent.Agent // what runner runs, which Warm runs too
	summarizer compaction.Summarizer
	compactAt  int // the tokens a request may reach before the chat compacts between turns
}

// New returns an Agent for c.Model; Local is for local models.
func New(c Config) (*Agent, error) {
	p, m, err := find(c)
	if err != nil {
		return nil, err
	}
	llm, gen, err := modelFor(c, p, m)
	if err != nil {
		return nil, err
	}
	return newAgent(c, retried{llm}, gen, int(m.ContextWindow), persona)
}

// newAgent takes the model's context window, which sizes compaction and
// picks the tools the model gets.
func newAgent(c Config, llm model.LLM, gen *genai.GenerateContentConfig, window int, prompt string) (*Agent, error) {
	kept := pictures{c.Pictures}
	client := mcp.NewClient(&mcp.Implementation{Name: AppName}, nil)
	client.AddSendingMiddleware(kept.keep)
	tools, err := mcptoolset.New(mcptoolset.Config{Client: client, Transport: c.Tools})
	if err != nil {
		return nil, err
	}
	if allowed := c.toolsFor(window); allowed != nil {
		// Every tool's description would take much of a small window.
		tools = tool.FilterToolset(tools, tool.AllowedToolsPredicate(allowed))
	}
	xenon, err := llmagent.New(llmagent.Config{
		Name:                  AppName,
		Model:                 llm,
		GenerateContentConfig: gen,
		Toolsets:              []tool.Toolset{tools},
		BeforeModelCallbacks:  []llmagent.BeforeModelCallback{kept.show},
		BeforeToolCallbacks:   []llmagent.BeforeToolCallback{c.guard},
		// Instruction would treat {braces} as template variables.
		InstructionProvider: func(agent.ReadonlyContext) (string, error) { return prompt, nil },
	})
	if err != nil {
		return nil, err
	}
	r, err := runner.New(runner.Config{
		AppName:           AppName,
		Agent:             xenon,
		SessionService:    c.Chats,
		AutoCreateSession: true,
		Compaction: &compaction.Config{
			// Only a turn that alone nears the window compacts as it runs, rather
			// than fail; compact compacts the others between turns.
			TokenThreshold:     int(float64(window) * overflowAt),
			EventRetentionSize: c.KeptEvents,
		},
	})
	if err != nil {
		return nil, err
	}
	summarizer, err := compaction.NewLLMSummarizer(compaction.LLMSummarizerConfig{Model: llm, GenerateContentConfig: gen})
	if err != nil {
		return nil, err
	}
	// Every request resends the chat, so compact early even with a large window.
	compactAt := min(c.CompactTokens, int(float64(window)*c.CompactAt))
	return &Agent{config: c, runner: r, xenon: xenon, summarizer: summarizer, compactAt: compactAt}, nil
}

// Warm has the model read the system prompt and tools, which every request
// starts with, so a model on this device has them cached before the first
// question. It sends what the first question of a new chat would send, to a
// chat kept only in memory, and lets the model write one token of the reply.
func (a *Agent) Warm(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	oneToken, err := plugin.New(plugin.Config{Name: "warm", BeforeModelCallback: func(_ agent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
		req.Config.MaxOutputTokens = 1
		return nil, nil
	}})
	if err != nil {
		return err
	}
	r, err := runner.New(runner.Config{
		AppName:           AppName,
		Agent:             a.xenon,
		SessionService:    session.InMemoryService(),
		AutoCreateSession: true,
		PluginConfig:      runner.PluginConfig{Plugins: []*plugin.Plugin{oneToken}},
	})
	if err != nil {
		return err
	}
	said := Content(time.Now().In(a.config.Zone), nil)
	for e, err := range r.Run(ctx, UserID, "warm", said, agent.RunConfig{StreamingMode: agent.StreamingModeSSE, MaxLLMCalls: 1}) {
		if err != nil || e.Author == AppName {
			return err
		}
	}
	return nil
}

// Message is something the person said, whose ID keeps it from being stored
// twice when it is sent again.
type Message struct {
	ID   string
	Text string
	On   string // the device the person wrote it on, when another device answers it
}

// messageIDKey names a message's ID in the metadata of the part that holds
// the message.
const messageIDKey = "messageID"

// Answer runs a turn of chat that answers messages, storing only those the
// chat doesn't hold, so a failed turn runs again and an answered one returns
// at once, and streams each reply's text and thoughts to onParts; cancel ctx
// to stop it, and don't overlap calls. A turn cut short leaves no tool call
// without an answer, and its tools never run again by themselves.
func (a *Agent) Answer(ctx context.Context, chat string, messages []Message, onParts func([]*genai.Part)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	// Taps and strokes on a device must land in the order the model gave them.
	ctx = platform.WithTaskRunner(ctx, inOrder)

	events, err := a.events(ctx, chat)
	if err != nil {
		return err
	}
	closed, err := a.closeOpenCalls(ctx, chat, events)
	if err != nil {
		return err
	}
	fresh := unstored(events, messages)
	if len(fresh) == 0 && (closed || answered(events)) {
		if closed {
			return ErrStopped // a turn cut short mid-tool; the next message's turn goes on from it
		}
		return nil
	}
	// With nothing new to store, the turn answers what the chat holds.
	var said *genai.Content
	if len(fresh) > 0 {
		said = Content(time.Now().In(a.config.Zone), fresh)
	}
	writing, invocation, err := a.run(ctx, chat, said, onParts)
	if err != nil || ctx.Err() != nil {
		a.closeLeftOpen(context.WithoutCancel(ctx), chat)
	}
	if err != nil {
		return err
	}
	if errors.Is(context.Cause(ctx), ErrStopped) {
		return a.stopped(context.WithoutCancel(ctx), chat, invocation, writing)
	}
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if err := a.compact(ctx, chat, a.compactAt); err != nil {
		log.Printf("thinking: couldn't compact %s: %v", chat, err) // the next turn's request is only larger
	}
	return nil
}

// run runs the model on chat, with said as the person's new words if any,
// until it answers or ctx ends. It returns the text of the reply it was
// writing when ctx ended, and the turn's invocation.
func (a *Agent) run(ctx context.Context, chat string, said *genai.Content, onParts func([]*genai.Part)) (writing, invocation string, err error) {
	run := agent.RunConfig{StreamingMode: agent.StreamingModeSSE, MaxLLMCalls: a.config.Steps}
	var text strings.Builder // the text of the reply being written, until it is stored
	for e, err := range a.runner.Run(ctx, UserID, chat, said, run) {
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			return "", invocation, err
		}
		if failed(e) {
			return "", invocation, &words.Word{Key: "chat.failed", Args: words.Args{"why": strings.TrimSpace(e.ErrorCode + " " + e.ErrorMessage)}}
		}
		if e.Author != AppName || e.Content == nil {
			continue
		}
		invocation = e.InvocationID
		if !e.Partial {
			text.Reset() // the reply is stored, whole
			continue
		}
		pieces := textAndThoughts(e.Content.Parts)
		if len(pieces) > 0 {
			onParts(pieces)
		}
		for _, p := range pieces {
			if !p.Thought {
				text.WriteString(p.Text)
			}
		}
	}
	return text.String(), invocation, nil
}

// closeLeftOpen closes the tool calls a turn cut short left open; should
// that fail, the chat's next turn closes them.
func (a *Agent) closeLeftOpen(ctx context.Context, chat string) {
	events, err := a.events(ctx, chat)
	if err == nil {
		_, err = a.closeOpenCalls(ctx, chat, events)
	}
	if err != nil {
		log.Printf("thinking: couldn't close the open tool calls of %s: %v", chat, err)
	}
}

// closeOpenCalls stores an interrupted answer to each tool call in events
// that has none, as a turn cut short leaves them, and reports whether there
// were any. Each answer is the same on every device, so two that close one
// call store one event.
func (a *Agent) closeOpenCalls(ctx context.Context, chat string, events []*session.Event) (bool, error) {
	open := openCalls(events)
	if len(open) == 0 {
		return false, nil
	}
	got, err := a.config.Chats.Get(ctx, &session.GetRequest{AppName: AppName, UserID: UserID, SessionID: chat})
	if err != nil {
		return false, err
	}
	for _, c := range open {
		if err := a.config.Chats.AppendEvent(ctx, got.Session, interrupted(c.event, c.call)); err != nil {
			return false, err
		}
	}
	return true, nil
}

// openCall is a tool call in the event that made it.
type openCall struct {
	event *session.Event
	call  *genai.FunctionCall
}

// openCalls lists the tool calls in events that no event answers.
func openCalls(events []*session.Event) []openCall {
	answered := map[string]bool{}
	for _, e := range events {
		if e.Content != nil {
			for _, p := range e.Content.Parts {
				if p.FunctionResponse != nil {
					answered[p.FunctionResponse.ID] = true
				}
			}
		}
	}
	var open []openCall
	for _, e := range events {
		if e.Content == nil {
			continue
		}
		for _, p := range e.Content.Parts {
			if call := p.FunctionCall; call != nil && call.ID != "" && !answered[call.ID] {
				open = append(open, openCall{e, call})
			}
		}
	}
	return open
}

// interruptedKey marks, in an event's custom metadata, the answer to a tool
// call that a turn cut short left open.
const interruptedKey = "interrupted"

// interrupted is the answer to call, in event, that its turn left open: in
// the call's turn, right after it, and as stored by the device that stored
// the call, with an ID made from the call's.
func interrupted(event *session.Event, call *genai.FunctionCall) *session.Event {
	e := session.NewEvent(context.Background(), event.InvocationID)
	e.ID = DerivedID(call.ID + "/interrupted")
	e.Author, e.Branch, e.IsolationScope = event.Author, event.Branch, event.IsolationScope
	e.Timestamp = event.Timestamp.Add(time.Microsecond)
	e.CustomMetadata = maps.Clone(event.CustomMetadata)
	if e.CustomMetadata == nil {
		e.CustomMetadata = map[string]any{}
	}
	e.CustomMetadata[interruptedKey] = true
	answer := &genai.FunctionResponse{ID: call.ID, Name: call.Name, Response: map[string]any{"error": "interrupted"}}
	e.Content = &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: answer}}}
	return e
}

// Interrupted reports whether e answers a tool call its turn left open.
// It is stored as it was made, with its time and device.
func Interrupted(e *session.Event) bool {
	is, _ := e.CustomMetadata[interruptedKey].(bool)
	return is
}

// DerivedID is an ID made from seed, the same on every device, and looking
// like the random ones.
func DerivedID(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:16])
}

// inOrder runs a response's tool calls one after another.
func inOrder(ctx context.Context, tasks []func(context.Context)) {
	for _, task := range tasks {
		task(ctx)
	}
}

// stopped ends a turn a person stopped, which was writing text: it returns
// ErrStopped, or nil if the turn had answered anyway by the time the stop
// came. The text is kept unless the chat stored it already, as when the
// stop came as its reply was stored.
func (a *Agent) stopped(ctx context.Context, chat, invocation, text string) error {
	events, err := a.events(ctx, chat)
	switch {
	case err != nil:
		return notKept(err)
	case answered(events):
		return nil
	case strings.TrimSpace(text) == "" || wroteLast(events):
		return ErrStopped
	}
	if err := a.keepStopped(ctx, chat, invocation, text); err != nil {
		return notKept(err)
	}
	return ErrStopped
}

// stoppedNotKept is ErrStopped for a turn whose text so far couldn't be
// kept, as a word for the app.
type stoppedNotKept struct{ *words.Word }

func (e stoppedNotKept) Unwrap() []error { return []error{ErrStopped, e.Word} }

func notKept(why error) error {
	return stoppedNotKept{&words.Word{Key: "chat.stopped_not_kept", Args: words.Args{"why": why.Error()}}}
}

// wroteLast reports whether the last of events is a reply xenon wrote
// rather than a tool's result.
func wroteLast(events []*session.Event) bool {
	e := lastEvent(events)
	return e != nil && e.Author == AppName && e.Content != nil &&
		!slices.ContainsFunc(e.Content.Parts, func(p *genai.Part) bool { return p.FunctionResponse != nil })
}

// keepStopped stores text, what a reply had written when it was stopped,
// as a reply of its own marked as stopped.
func (a *Agent) keepStopped(ctx context.Context, chat, invocation, text string) error {
	got, err := a.config.Chats.Get(ctx, &session.GetRequest{AppName: AppName, UserID: UserID, SessionID: chat})
	if err != nil {
		return err
	}
	e := session.NewEvent(ctx, invocation)
	e.Author, e.Content = AppName, genai.NewContentFromText(text, genai.RoleModel)
	MarkStopped(e)
	return a.config.Chats.AppendEvent(ctx, got.Session, e)
}

// stoppedKey marks, in a stored reply's custom metadata, one that was
// stopped.
const stoppedKey = "stopped"

// MarkStopped marks e as a reply that was stopped, which holds what it had
// written by then.
func MarkStopped(e *session.Event) {
	if e.CustomMetadata == nil {
		e.CustomMetadata = map[string]any{}
	}
	e.CustomMetadata[stoppedKey] = true
}

// Stopped reports whether e is a reply that was stopped.
func Stopped(e *session.Event) bool {
	stopped, _ := e.CustomMetadata[stoppedKey].(bool)
	return stopped
}

// textAndThoughts keeps the parts of a reply that hold text or thoughts:
// only they stream. A reply's tool calls are stored with it, once whole.
func textAndThoughts(parts []*genai.Part) []*genai.Part {
	return slices.DeleteFunc(slices.Clone(parts), func(p *genai.Part) bool { return p.Text == "" })
}

// events lists what chat holds; a chat not started yet holds nothing.
func (a *Agent) events(ctx context.Context, chat string) ([]*session.Event, error) {
	got, err := a.config.Chats.Get(ctx, &session.GetRequest{AppName: AppName, UserID: UserID, SessionID: chat})
	if errors.Is(err, session.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return slices.Collect(got.Session.Events().All()), nil
}

// guard has Config.Guard check a tool call against the chat's latest
// message, which a turn run again without new messages still has, and
// maybe answer it in the tool's place.
func (c Config) guard(ctx agent.Context, t tool.Tool, args map[string]any) (map[string]any, error) {
	if c.Guard == nil {
		return nil, nil
	}
	// A tool's context has no Session(), so read the chat from the store.
	got, err := c.Chats.Get(ctx, &session.GetRequest{AppName: AppName, UserID: UserID, SessionID: ctx.SessionID()})
	if err != nil {
		return nil, err
	}
	return c.Guard(ctx, latestSaid(slices.Collect(got.Session.Events().All())), t.Name(), args)
}

// latestSaid is the text of the messages the chat got last.
func latestSaid(events []*session.Event) string {
	var said []string
	for _, e := range slices.Backward(events) {
		for _, m := range Said(e) {
			said = append(said, m.Text)
		}
		if len(said) > 0 {
			break
		}
	}
	return strings.Join(said, "\n")
}

// Content is what the person tells the model in one turn: the time, then
// each message in a part of its own that carries the message's ID.
func Content(now time.Time, messages []Message) *genai.Content {
	// Timestamp the turn, not the system prompt, so the prompt stays cacheable.
	on := ""
	if len(messages) > 0 {
		on = messages[len(messages)-1].On
	}
	parts := []*genai.Part{genai.NewPartFromText(stamp(now, on))}
	for _, m := range messages {
		parts = append(parts, &genai.Part{Text: m.Text, PartMetadata: map[string]any{messageIDKey: m.ID}})
	}
	return genai.NewContentFromParts(parts, genai.RoleUser)
}

// Said lists the messages a stored event holds: none unless the person
// said them.
func Said(e *session.Event) []Message {
	if e.Author != "user" || e.Content == nil {
		return nil
	}
	var messages []Message
	for _, p := range e.Content.Parts {
		if id, ok := p.PartMetadata[messageIDKey].(string); ok {
			messages = append(messages, Message{ID: id, Text: p.Text})
		}
	}
	return messages
}

// unstored keeps the messages that events don't hold yet.
func unstored(events []*session.Event, messages []Message) []Message {
	stored := map[string]bool{}
	for _, e := range events {
		for _, m := range Said(e) {
			stored[m.ID] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(messages), func(m Message) bool { return stored[m.ID] })
}

// answered reports whether xenon has replied to everything in events: the
// last of them is its final reply, or nothing has been said.
func answered(events []*session.Event) bool {
	e := lastEvent(events)
	return e == nil || e.Author == AppName && e.IsFinalResponse() && !failed(e)
}

// lastEvent is the last of events, leaving out compaction's bookkeeping, or nil.
func lastEvent(events []*session.Event) *session.Event {
	for _, e := range slices.Backward(events) {
		if e.Actions.Compaction == nil {
			return e
		}
	}
	return nil
}

// failed reports whether e tells of an error, such as a model that refused.
func failed(e *session.Event) bool {
	return e.ErrorCode != "" || e.ErrorMessage != ""
}

// stamp is the person's time, and the device they write on when it isn't
// this one, as a context note, which reads as xenon's rather than as words
// of theirs to answer or repeat.
func stamp(now time.Time, on string) string {
	note := "The person's local time is " + now.Format("Monday 2 January 2006, 15:04 MST") + "."
	if on != "" {
		note += " They are writing on " + on + ", not this device: act on " + on + " through use_device unless they name another device."
	}
	return "<context>" + note + "</context>"
}
