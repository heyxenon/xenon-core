package bind

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"time"
)

type toolResult struct {
	Result map[string]any `json:"result"`
	Error  string         `json:"error"`
}

// runOnApp sends the app a "tool" event and waits for its Call("result").
// When ctx ends first, as when the person stops the turn, the app hears
// "cancel_tool" {"id"} and stops that call; Go waits up to stopWait for its
// answer, so the next acting tool doesn't act over it.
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
		// The app stops between steps and lets go of held keys; until it has,
		// the next acting tool would act over this one.
		select {
		case <-done:
		case <-time.After(stopWait):
		}
		return nil, ctx.Err()
	}
}

// stopWait is how long a cancelled call waits for the app to stop. A test
// shortens it.
var stopWait = 3 * time.Second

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
	// A stopped call's answer can come after its wait gave up.
	if !ok {
		return "{}", nil
	}
	done <- in.toolResult
	return "{}", nil
}
