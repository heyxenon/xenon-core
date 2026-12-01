// Package libxenon is the Go code shared by every xenon app.
package libxenon

import (
	_ "embed"
	"encoding/json"

	"github.com/tailscale/hujson"

	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/providers"
	"github.com/heyxenon/xenon/libxenon/thinking"
	"github.com/heyxenon/xenon/libxenon/voice"
)

// Config is xenon.jsonc, one section per feature.
type Config struct {
	Network  network.Config     `json:"network"`
	Thinking thinking.Config    `json:"thinking"`
	Voice    voice.Config       `json:"voice"`
	Accounts []providers.Config `json:"accounts"`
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
