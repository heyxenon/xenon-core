package thinking

import (
	"time"

	"google.golang.org/adk/v2/tool"
)

// Config holds the thinking settings. Dir, Zone and Model are per device and
// set by the app; the rest come from xenon.json.
type Config struct {
	CompactTokens  int     `json:"compactTokens"`  // compact once a chat is this long
	CompactAt      float64 `json:"compactAt"`      // or this fraction of the context window, if smaller
	KeptEvents     int     `json:"keptEvents"`     // recent events kept verbatim when compacting
	Effort         string  `json:"effort"`         // reasoning effort, if the model supports it
	Steps          int     `json:"steps"`          // max model calls per turn
	WaitSeconds    int     `json:"waitSeconds"`    // timeout for response headers
	SilenceSeconds int     `json:"silenceSeconds"` // idle timeout while a turn runs
	SmallWindow    int     `json:"smallWindow"`    // a model with a context window this small gets only SmallTools

	Dir        string         `json:"-"`
	Zone       *time.Location `json:"-"` // Go's local zone is UTC on mobile
	Model      Model          `json:"-"`
	Toolsets   []tool.Toolset `json:"-"`
	SmallTools []string       `json:"-"`
}

// Model is a provider and model from catwalk, e.g. anthropic and claude-opus-5-5.
type Model struct {
	Provider string
	Name     string
	Key      string
}
