package thinking

import (
	"context"
	"time"

	"charm.land/catwalk/v3/pkg/catwalk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/adk/v2/session"

	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/thinking/local"
)

// Config holds the thinking settings: Chats, Zone, Model and Accounts come
// from the app, per device, and the rest from xenon.jsonc.
type Config struct {
	CompactTurns    int     `json:"compactTurns"`    // after this many turns since the last compaction, compacts them
	CompactAt       float64 `json:"compactAt"`       // a turn whose prompt fills this much of the context window compacts as it runs
	KeptEvents      int     `json:"keptEvents"`      // recent events kept verbatim when a turn compacts as it runs
	Effort          string  `json:"effort"`          // reasoning effort, if the model supports it
	Steps           int     `json:"steps"`           // max model calls per turn
	WaitSeconds     int     `json:"waitSeconds"`     // timeout for response headers
	SilenceSeconds  int     `json:"silenceSeconds"`  // a model reply that streams nothing this long ends; 0 waits for ever
	EssentialWindow int     `json:"essentialWindow"` // a model with a context window this small gets only EssentialTools
	StandardWindow  int     `json:"standardWindow"`  // and one up to this window, only StandardTools
	// LocalModels are the models xenon offers to run on the device, from a
	// small phone up to a computer with a graphics card.
	LocalModels []LocalModel `json:"localModels"`
	Local       local.Config `json:"local"` // how llama-server runs them
	// EndpointPresets are the servers the Model page offers to fill in, such as Ollama.
	EndpointPresets []Endpoint `json:"endpointPresets"`

	Chats          session.Service     `json:"-"` // where the chats are kept
	Pictures       string              `json:"-"` // the folder that keeps the pictures tools return
	Zone           *time.Location      `json:"-"` // Go's local zone is UTC on mobile
	Model          Model               `json:"-"`
	Accounts       map[string]Account  `json:"-"` // by provider: those called with a sign-in, not a key
	Endpoints      map[string]Endpoint `json:"-"` // by provider: the person's own servers
	Tools          mcp.Transport       `json:"-"` // reaches the tools the model can call
	EssentialTools []string            `json:"-"`
	StandardTools  []string            `json:"-"` // EssentialTools and the standard ones

	// Guard refuses a tool call that a chat whose latest message is said
	// may not make, such as one a plugin started, or answers it in the
	// tool's place; nil lets every call through.
	Guard func(ctx context.Context, said, tool string, args map[string]any) (map[string]any, error) `json:"-"`
}

// toolsFor names the tools a model with this context window gets, or nil for
// every tool.
func (c Config) toolsFor(window int) []string {
	switch {
	case window <= c.EssentialWindow:
		return c.EssentialTools
	case window <= c.StandardWindow:
		return c.StandardTools
	}
	return nil
}

// LocalModel is a model xenon offers to run on the device, with what the
// Model page says of it.
type LocalModel struct {
	catwalk.Model
	Size  int64      `json:"size"`  // the bytes it downloads
	About words.Word `json:"about"` // the word for what it's good for
}

// Model is a catwalk provider and model, e.g. anthropic and claude-opus-5-5,
// with a key unless the provider is an account's, such as chatgpt.
type Model struct {
	Provider string
	Name     string
	Key      string
	Think    bool // a local model thinks before it answers
}
