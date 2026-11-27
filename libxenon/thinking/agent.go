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

// Ask sends text to chat and streams the reply parts to onParts. It returns
// when the turn ends; cancel ctx to stop it. Calls must not overlap.
func (a *Agent) Ask(ctx context.Context, chat, text string, onParts func([]*genai.Part)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timeout := time.Duration(a.config.SilenceSeconds) * time.Second
	idle := time.AfterFunc(timeout, func() { cancel(errIdle) })
	defer idle.Stop()

	// Timestamp the message, not the system prompt, so the prompt stays cacheable.
	msg := genai.NewContentFromText(stamp(time.Now().In(a.config.Zone))+text, genai.RoleUser)
	if a.unanswered(ctx, chat, text) {
		msg = nil // retry: the failed turn already stored it
	}
	run := agent.RunConfig{StreamingMode: agent.StreamingModeSSE, MaxLLMCalls: a.config.Steps}
	streamed := false
	for e, err := range a.runner.Run(ctx, userID, chat, msg, run) {
		idle.Reset(timeout)
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if err != nil {
			return err
		}
		if e.ErrorCode != "" || e.ErrorMessage != "" {
			return errors.New(strings.TrimSpace(e.ErrorCode + " " + e.ErrorMessage))
		}
		if e.Author != appName || e.Content == nil {
			continue
		}
		parts := e.Content.Parts
		if streamed && !e.Partial {
			// The final event repeats the streamed text; keep only new parts
			// such as tool calls.
			parts = slices.DeleteFunc(slices.Clone(parts), func(p *genai.Part) bool { return p.Text != "" || p.Thought })
		}
		streamed = e.Partial
		if len(parts) > 0 {
			onParts(parts)
		}
	}
	return context.Cause(ctx) // nil unless cancelled
}

// unanswered reports whether the chat ends with text and no reply.
func (a *Agent) unanswered(ctx context.Context, chat, text string) bool {
	got, err := a.chats.Get(ctx, &session.GetRequest{AppName: appName, UserID: userID, SessionID: chat})
	if err != nil {
		return false
	}
	events := got.Session.Events()
	if events.Len() == 0 {
		return false
	}
	last := events.At(events.Len() - 1)
	if last.Author != "user" || last.Content == nil || len(last.Content.Parts) != 1 {
		return false
	}
	_, sent, _ := strings.Cut(last.Content.Parts[0].Text, "] ")
	return sent == text
}

func stamp(now time.Time) string {
	return "[now " + now.Format("Monday 2006-01-02 15:04 MST") + "] "
}
