package thinking

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
)

// Request is the body a turn that answers text in chat would send the model
// on this device, made without sending it or storing anything: a voice draft
// is answered from only when it is that request, byte for byte
// (shared/llama/patches/speculative-draft.patch). It runs the turn on a copy
// of the chat kept in memory, and stops it as the model is called. Only an
// Agent from Local has one; any other would send the request.
func (a *Agent) Request(ctx context.Context, chat, text string) ([]byte, error) {
	events, err := a.events(ctx, chat)
	if err != nil {
		return nil, err
	}
	copied := session.InMemoryService()
	got, err := copied.Create(ctx, &session.CreateRequest{AppName: AppName, UserID: UserID, SessionID: chat})
	if err != nil {
		return nil, err
	}
	for _, e := range events {
		if err := copied.AppendEvent(ctx, got.Session, e); err != nil {
			return nil, err
		}
	}
	// No compaction: a turn that compacts first asks for something else, and
	// its draft is then simply not answered from.
	r, err := runner.New(runner.Config{AppName: AppName, Agent: a.xenon, SessionService: copied})
	if err != nil {
		return nil, err
	}
	kept := &captured{}
	ctx, kept.stop = context.WithCancel(context.WithValue(ctx, captureKey{}, kept))
	defer kept.stop()
	said := Content(time.Now().In(a.config.Zone), []Message{{Text: text}})
	for _, err := range r.Run(ctx, UserID, chat, said, agent.RunConfig{StreamingMode: agent.StreamingModeSSE, MaxLLMCalls: 1}) {
		if err != nil || kept.body != nil {
			break
		}
	}
	if kept.body == nil {
		return nil, errNotAsked
	}
	return kept.body, nil
}

var errNotAsked = errors.New("the turn didn't ask the model")

// captureKey keys a context whose request to the model capture keeps.
type captureKey struct{}

// captured is the body of the request a dry run made; stop ends the dry
// run once the body is kept, or the model client retries the request it
// couldn't send, twice, for 1.1-1.5 s.
type captured struct {
	body []byte
	stop context.CancelFunc
}

// capture sends each request on to llama-server through next, except one
// made with Request's context, whose body it keeps instead of sending.
type capture struct{ next http.RoundTripper }

func (c capture) RoundTrip(r *http.Request) (*http.Response, error) {
	kept, ok := r.Context().Value(captureKey{}).(*captured)
	if !ok {
		return c.next.RoundTrip(r)
	}
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	kept.body = body
	kept.stop()
	return nil, errNotAsked
}
