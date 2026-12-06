// Package libxenon is the Go code shared by every xenon app.
package libxenon

import (
	_ "embed"
	"encoding/json"

	"github.com/heyxenon/xenon/libxenon/internal/update"
	"github.com/heyxenon/xenon/libxenon/internal/usage"
	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/providers"
	"github.com/heyxenon/xenon/libxenon/thinking"
)

// Config is xenon.json, one section per feature.
type Config struct {
	Network  network.Config     `json:"network"`
	Thinking thinking.Config    `json:"thinking"`
	Accounts []providers.Config `json:"accounts"`
	Update   update.Config      `json:"update"`
	Usage    usage.Config       `json:"usage"`
}

//go:embed xenon.json
var xenonJSON []byte

// LoadConfig reads the xenon.json built into the program.
func LoadConfig() (Config, error) {
	var c Config
	err := json.Unmarshal(xenonJSON, &c)
	return c, err
}
