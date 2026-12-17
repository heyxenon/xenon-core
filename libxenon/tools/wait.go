package tools

import (
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/wait"
)

// appWait is how long Go waits for one of the app's tools: wait.Limit, unless
// the catalogue gives the tool longer.
func appWait(name string) time.Duration {
	if e, ok := entryNamed(name); ok && e.WaitSeconds > 0 {
		return time.Duration(e.WaitSeconds) * time.Second
	}
	return wait.Limit
}
