package tools

import (
	"context"
	"testing"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/wait"
)

// An app tool that never answers gives up after the limit with a sentence.
func TestWaitLimit(t *testing.T) {
	wait.Limit = 10 * time.Millisecond
	t.Cleanup(func() { wait.Limit = time.Minute })
	silent := Device{RunOnApp: func(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	if _, _, err := silent.appToolResult(t.Context(), "screen", nil); err != wait.ErrWaiting {
		t.Errorf("an app that never answers gave %v", err)
	}
}
