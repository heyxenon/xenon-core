package local

import (
	"time"

	"github.com/heyxenon/xenon-core/libxenon/thinking/local/device"
)

// Config is xenon.jsonc's "local", in "thinking": the fixed values
// llama-server runs with (README.md#flags).
type Config struct {
	Slots               int           `json:"slots"`
	CacheRAM            int           `json:"cacheRam"`
	Checkpoints         int           `json:"checkpoints"`
	PhoneWindow         int           `json:"phoneWindow"`
	PictureTokens       int           `json:"pictureTokens"`
	HealthPollSeconds   float64       `json:"healthPollSeconds"`
	ListTimeoutSeconds  float64       `json:"listTimeoutSeconds"`
	StartTimeoutSeconds float64       `json:"startTimeoutSeconds"`
	Device              device.Config `json:"device"`
}

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }
