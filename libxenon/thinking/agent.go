// Package thinking runs the assistant: chats answered by one model through ADK.
package thinking

import (
	"context"
	_ "embed"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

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
	db, err := openChats(c.Dir)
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

// openChats opens chats.db in dir, making it if there is none.
func openChats(dir string) (*gorm.DB, error) {
	// gormlite's SQLite reaches files through Go's os package; drivers built
	// on modernc make raw calls such as lstat, which Android kills on x86_64.
	// ADK logs "record not found" for every new chat.
	return gorm.Open(gormlite.Open(sqliteURI(filepath.Join(dir, "chats.db"))), &gorm.Config{Logger: logger.Discard})
}

// sqliteSettings are how chats.db is opened:
//   - A turn and a rename may write at once. Taking the write lock as each
//     transaction begins, rather than on its first write, lets the second
//     wait for the first, up to 5 seconds, instead of failing.
//   - Times are kept as microseconds since 1970. ADK orders a chat's events
//     by time as the database holds it, and text times, such as RFC 3339
//     with its fractions cut short, don't sort as the times do.
const sqliteSettings = "_pragma=busy_timeout(5000)&_txlock=immediate&_timefmt=unixepoch_micro"

// sqliteURI is the file: URI that opens the database at path with
// sqliteSettings, which the driver reads only from a file: URI. It has no
// "//", so a path on Windows stays C:/… rather than becoming /C:/….
func sqliteURI(path string) string {
	return (&url.URL{Scheme: "file", OmitHost: true, Path: filepath.ToSlash(path), RawQuery: sqliteSettings}).String()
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
