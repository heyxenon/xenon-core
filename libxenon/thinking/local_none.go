//go:build !((linux || windows || darwin) && (amd64 || arm64) && !ios && !nolocal)

package thinking

import (
	"context"

	"charm.land/catwalk/v3/pkg/catwalk"

	"github.com/heyxenon/xenon/libxenon/internal/words"
)

// No model runs on this device, so none is offered.
var localModels []catwalk.Provider

type LocalModel struct {
	Window int
}

func LoadLocal(ctx context.Context, s LocalSource) (*LocalModel, error) {
	return nil, &words.Word{Key: "model.unknown", Args: words.Args{"model": s.Model}}
}

func (m *LocalModel) Close() {}

func NewLocal(c Config, m *LocalModel) (*Agent, error) {
	return nil, &words.Word{Key: "model.unknown", Args: words.Args{"model": c.Model.Name}}
}
