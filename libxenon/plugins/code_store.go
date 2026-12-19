//go:build store

package plugins

import (
	"context"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

// run refuses a plugin's code: store builds run none, so the model can't
// make code that runs without it.
func (p *Plugins) run(context.Context, Plugin, Event, limits) error {
	return &words.Word{Key: "plugins.no_code_here"}
}
