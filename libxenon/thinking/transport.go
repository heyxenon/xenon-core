package thinking

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

// replySilence is how long a reply may stream nothing before it counts as
// stalled. A model thinking hard still streams its thoughts. A test shortens
// it.
var replySilence = time.Minute

var errStalled = errors.New("The model stopped answering for a minute. Try again.")

// bounded is the transport every model call goes over: it waits WaitSeconds
// at most for a reply's headers, and ends a reply that then goes silent, as
// a stream can stall with its connection still open.
func bounded(c Config) http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = time.Duration(c.WaitSeconds) * time.Second
	return stallGuard{t}
}

// stallGuard ends a reply whose body sends nothing for replySilence.
type stallGuard struct{ base http.RoundTripper }

func (g stallGuard) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(req.Context())
	resp, err := g.base.RoundTrip(req.WithContext(ctx))
	if err != nil {
		cancel(nil)
		return nil, err
	}
	stalled := time.AfterFunc(replySilence, func() { cancel(errStalled) })
	resp.Body = &watchedBody{ReadCloser: resp.Body, ctx: ctx, cancel: cancel, stalled: stalled}
	return resp, nil
}

// watchedBody is a reply's body that restarts its stall timer on every read.
type watchedBody struct {
	io.ReadCloser
	ctx     context.Context
	cancel  context.CancelCauseFunc
	stalled *time.Timer
}

func (b *watchedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.stalled.Reset(replySilence)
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
