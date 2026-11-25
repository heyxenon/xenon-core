// Package thinking runs the assistant: chats answered by one model through ADK.
package thinking

import (
	"context"
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/session/compaction"
	"google.golang.org/adk/v2/session/database"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/mcptoolset"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon/libxenon/internal/sqlite"
)

const (
	appName = "xenon"
	userID  = "user"
)

var (
	//go:embed persona.md
	persona string
	//go:embed persona-small.md
	personaSmall string // for local models
)

var errIdle = errors.New("model stopped responding")

// Agent answers messages with one model and keeps chats in <dir>/chats.db.
type Agent struct {
	config Config
	chats  session.Service
	runner *runner.Runner
}

// New returns an Agent for c.Model; NewLocal is for local models.
func New(c Config) (*Agent, error) {
	p, m, err := find(c.Model)
	if err != nil {
		return nil, err
	}
	llm, gen, err := modelFor(c, p, m)
	if err != nil {
		return nil, err
	}
	return newAgent(c, llm, gen, int(m.ContextWindow), persona)
}

// newAgent takes the model's context window, which sizes compaction and
// picks the tools the model gets.
func newAgent(c Config, llm model.LLM, gen *genai.GenerateContentConfig, window int, prompt string) (*Agent, error) {
	kept := &pictures{}
	client := mcp.NewClient(&mcp.Implementation{Name: appName}, nil)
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
		Name:                  appName,
		Model:                 llm,
		GenerateContentConfig: gen,
		Toolsets:              []tool.Toolset{tools},
		BeforeModelCallbacks:  []llmagent.BeforeModelCallback{kept.show},
		// Instruction would treat {braces} as template variables.
		InstructionProvider: func(agent.ReadonlyContext) (string, error) { return prompt, nil },
	})
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return nil, err
	}
	db, err := sqlite.Open(filepath.Join(c.Dir, "chats.db"))
	if err != nil {
		return nil, err
	}
	chats, err := database.NewSessionServiceFromDB(db)
	if err != nil {
		return nil, err
	}
	if err := database.AutoMigrate(chats); err != nil {
		return nil, err
	}
	r, err := runner.New(runner.Config{
		AppName:           appName,
		Agent:             xenon,
		SessionService:    chats,
		AutoCreateSession: true,
		Compaction: &compaction.Config{
			// Every request resends the chat, so compact early even with a large window.
			TokenThreshold:     min(c.CompactTokens, int(float64(window)*c.CompactAt)),
			EventRetentionSize: c.KeptEvents,
		},
	})
	if err != nil {
		return nil, err
	}
	return &Agent{config: c, chats: chats, runner: r}, nil
}

// Message is something the person said, whose ID keeps it from being stored
// twice when it is sent again.
type Message struct {
	ID   string
	Text string
}

// messageIDKey names a message's ID in the metadata of the part that holds
// the message.
const messageIDKey = "messageID"

// Answer runs a turn of chat that answers messages, storing only those the
// chat doesn't hold, so a failed turn runs again and an answered one returns
// at once, and streams each reply's text and thoughts to onParts; cancel ctx
// to stop it, and don't overlap calls.
func (a *Agent) Answer(ctx context.Context, chat string, messages []Message, onParts func([]*genai.Part)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timeout := time.Duration(a.config.SilenceSeconds) * time.Second
	idle := time.AfterFunc(timeout, func() { cancel(errIdle) })
	defer idle.Stop()

	events, err := a.events(ctx, chat)
	if err != nil {
		return err
	}
	fresh := unstored(events, messages)
	if len(fresh) == 0 && answered(events) {
		return nil
	}
	// With nothing new to store, the turn answers what the chat holds.
	var said *genai.Content
	if len(fresh) > 0 {
		said = content(time.Now().In(a.config.Zone), fresh)
	}
	run := agent.RunConfig{StreamingMode: agent.StreamingModeSSE, MaxLLMCalls: a.config.Steps}
	for e, err := range a.runner.Run(ctx, userID, chat, said, run) {
		idle.Reset(timeout)
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if err != nil {
			return err
		}
		if failed(e) {
			return errors.New(strings.TrimSpace(e.ErrorCode + " " + e.ErrorMessage))
		}
		if e.Partial && e.Author == appName && e.Content != nil {
			if pieces := textAndThoughts(e.Content.Parts); len(pieces) > 0 {
				onParts(pieces)
			}
		}
	}
	return context.Cause(ctx) // nil unless cancelled
}

// textAndThoughts keeps the parts of a reply that hold text or thoughts:
// only they stream. A reply's tool calls are stored with it, once whole.
func textAndThoughts(parts []*genai.Part) []*genai.Part {
	return slices.DeleteFunc(slices.Clone(parts), func(p *genai.Part) bool { return p.Text == "" })
}

// events lists what chat holds; a chat not started yet holds nothing.
func (a *Agent) events(ctx context.Context, chat string) ([]*session.Event, error) {
	got, err := a.chats.Get(ctx, &session.GetRequest{AppName: appName, UserID: userID, SessionID: chat})
	if errors.Is(err, session.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return slices.Collect(got.Session.Events().All()), nil
}

// content is what the person tells the model in one turn: the time, then
// each message in a part of its own that carries the message's ID.
func content(now time.Time, messages []Message) *genai.Content {
	// Timestamp the turn, not the system prompt, so the prompt stays cacheable.
	parts := []*genai.Part{genai.NewPartFromText(stamp(now))}
	for _, m := range messages {
		parts = append(parts, &genai.Part{Text: m.Text, PartMetadata: map[string]any{messageIDKey: m.ID}})
	}
	return genai.NewContentFromParts(parts, genai.RoleUser)
}

// said lists the messages a stored event holds: none unless the person
// said them.
func said(e *session.Event) []Message {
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
		for _, m := range said(e) {
			stored[m.ID] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(messages), func(m Message) bool { return stored[m.ID] })
}

// answered reports whether xenon has replied to everything in events: the
// last of them, leaving out compaction's bookkeeping, is its final reply.
func answered(events []*session.Event) bool {
	for _, e := range slices.Backward(events) {
		if e.Actions.Compaction != nil {
			continue
		}
		return e.Author == appName && e.IsFinalResponse() && !failed(e)
	}
	return true // nothing has been said
}

// failed reports whether e tells of an error, such as a model that refused.
func failed(e *session.Event) bool {
	return e.ErrorCode != "" || e.ErrorMessage != ""
}

func stamp(now time.Time) string {
	return "[now " + now.Format("Monday 2006-01-02 15:04 MST") + "]"
}
