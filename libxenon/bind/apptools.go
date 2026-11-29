package bind

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
)

type toolResult struct {
	Result map[string]any `json:"result"`
	Error  string         `json:"error"`
}

// runOnApp sends the app a "tool" event and waits for its Call("result").
// When ctx ends first, as when the person stops the turn, the app hears
// "cancel_tool" {"id"} and stops that call; nothing waits for its result.
func (x *Xenon) runOnApp(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	id := rand.Text()
	done := make(chan toolResult, 1)
	x.mu.Lock()
	x.toolCalls[id] = done
	x.mu.Unlock()
	defer func() {
		x.mu.Lock()
		delete(x.toolCalls, id)
		x.mu.Unlock()
	}()

	// An app can run the tool before Event returns, as Android's does, so
	// the event goes from its own goroutine and ctx can end the wait.
	go x.send("tool", map[string]any{"id": id, "name": name, "arguments": args})
	select {
	case r := <-done:
		if r.Error != "" {
			return nil, errors.New(r.Error)
		}
		return r.Result, nil
	case <-ctx.Done():
		go x.send("cancel_tool", map[string]any{"id": id})
		return nil, ctx.Err()
	}
}

// result takes the app's answer to a "tool" event: {"id", "result"} or {"id", "error"}.
func (x *Xenon) result(args string) (string, error) {
	var in struct {
		ID string `json:"id"`
		toolResult
	}
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	x.mu.Lock()
	done, ok := x.toolCalls[in.ID]
	x.mu.Unlock()
	if !ok {
		return "", fmt.Errorf("no tool call %q is waiting", in.ID)
	}
	done <- in.toolResult
	return "{}", nil
}
