package thinking

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

var errStalled = &words.Word{Key: "chat.model_silent"}

// bounded is the transport every model call goes over: it waits WaitSeconds
// at most for a reply's headers, and ends a reply that then goes silent for
// SilenceSeconds, as a stream can stall with its connection still open. A
// model thinking hard still streams its thoughts.
func bounded(c Config) http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = time.Duration(c.WaitSeconds) * time.Second
	if c.SilenceSeconds <= 0 {
		return t
	}
	return stallGuard{t, time.Duration(c.SilenceSeconds) * time.Second}
}

// stallGuard ends a reply whose body sends nothing for silence.
type stallGuard struct {
	base    http.RoundTripper
	silence time.Duration
}

func (g stallGuard) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(req.Context())
	resp, err := g.base.RoundTrip(req.WithContext(ctx))
	if err != nil {
		cancel(nil)
		return nil, err
	}
	stalled := time.AfterFunc(g.silence, func() { cancel(errStalled) })
	resp.Body = &watchedBody{ReadCloser: resp.Body, ctx: ctx, cancel: cancel, stalled: stalled, silence: g.silence}
	return resp, nil
}

// watchedBody is a reply's body that restarts its stall timer on every read.
type watchedBody struct {
	io.ReadCloser
	ctx     context.Context
	cancel  context.CancelCauseFunc
	stalled *time.Timer
	silence time.Duration
}

func (b *watchedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.stalled.Reset(b.silence)
	if err != nil && errors.Is(context.Cause(b.ctx), errStalled) {
		return n, errStalled
	}
	return n, err
}

func (b *watchedBody) Close() error {
	b.stalled.Stop()
	b.cancel(nil)
	return b.ReadCloser.Close()
}
