package bind

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"

	"google.golang.org/genai"

	"github.com/heyxenon/xenon/libxenon/thinking"
)

// ask starts a turn in the background and returns at once. Reply parts come
// as "step" events (genai parts) and the end as "done", with "error" unless
// the turn succeeded or was stopped.
func (x *Xenon) ask(args string) (string, error) {
	var in struct{ Chat, Text string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", err
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.agent == nil {
		return "", cmp.Or(x.agentErr, errors.New("no model configured"))
	}
	if x.cancelAsk != nil {
		return "", errors.New("already answering")
	}
	ctx, cancel := context.WithCancel(x.ctx)
	x.cancelAsk = cancel
	agent := x.agent
	go func() {
		onParts := func(parts []*genai.Part) {
			x.send("step", map[string]any{"chat": in.Chat, "parts": parts})
		}
		said := []thinking.Message{{ID: rand.Text(), Text: in.Text}}
		err := agent.Answer(ctx, in.Chat, said, onParts)
		x.mu.Lock()
		x.cancelAsk = nil
		x.mu.Unlock()
		cancel()

		done := map[string]string{"chat": in.Chat}
		if err != nil && !errors.Is(err, context.Canceled) {
			done["error"] = err.Error()
		}
		x.send("done", done)
	}()
	return "{}", nil
}
