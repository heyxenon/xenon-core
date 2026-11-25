package tools

import (
	"context"
	"testing"
	"time"
)

// A read held by a prompt, and an app tool that never answers, both give up
// after the limit with a sentence.
func TestWaitLimit(t *testing.T) {
	waitLimit = 10 * time.Millisecond
	t.Cleanup(func() { waitLimit = time.Minute })
	held := make(chan struct{})
	defer close(held)

	prompted := func(string) (int, error) {
		<-held
		return 0, nil
	}
	if _, err := readWithinLimit(prompted, "Downloads"); err != errWaiting {
		t.Errorf("a held read gave %v", err)
	}

	silent := Device{RunOnApp: func(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	if _, _, err := silent.appToolResult(t.Context(), "screen", nil); err != errWaiting {
		t.Errorf("an app that never answers gave %v", err)
	}
}
