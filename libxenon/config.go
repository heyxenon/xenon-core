// Package libxenon is the Go code shared by every xenon app.
package libxenon

import (
	_ "embed"
	"encoding/json"

	"github.com/tailscale/hujson"

	"github.com/heyxenon/xenon-core/libxenon/internal/update"
	"github.com/heyxenon/xenon-core/libxenon/internal/usage"
	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/providers"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
	"github.com/heyxenon/xenon-core/libxenon/voice"
)

// Config is xenon.jsonc, one section per feature.
type Config struct {
	Network  network.Config     `json:"network"`
	Thinking thinking.Config    `json:"thinking"`
	Voice    voice.Config       `json:"voice"`
	Accounts []providers.Config `json:"accounts"`
	Update   update.Config      `json:"update"`
	Usage    usage.Config       `json:"usage"`
}

//go:embed xenon.jsonc
var xenonJSONC []byte

// LoadConfig reads the xenon.jsonc built into the program: JSON with
// comments and trailing commas.
func LoadConfig() (Config, error) {
	var c Config
	plain, err := hujson.Standardize(xenonJSONC)
	if err == nil {
		err = json.Unmarshal(plain, &c)
	}
	return c, err
}
