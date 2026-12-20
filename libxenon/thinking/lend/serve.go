// Package lend lets the person's other devices use the model this device
// runs, and this device use theirs. Only the model calls cross: the borrower
// keeps the turn, its tools and the chat.
package lend

import (
	"context"
	"errors"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"
)

// prefix is where the lent model's API is on the peer server, as llama-server
// serves it under /v1.
const prefix = "/model"

// The refusals a lender answers with, which the borrower turns into words.
var (
	ErrNotLending = errors.New("this device doesn't lend its model")
	ErrStopped    = errors.New("the model here isn't running")
)

const (
	// maxRequest bounds one call's body, which resends the chat with its pictures.
	maxRequest = 32 << 20
	// queueWait is how long a borrowed call waits for the one before it.
	queueWait = 20 * time.Second
)

// Lender serves this device's running model to its other devices.
type Lender struct {
	model func() (*http.Client, error)
	busy  func(bool)
	// One borrowed call at a time: llama-server has one slot, so more would
	// only queue there, ahead of this device's own chats.
	gate chan struct{}
}

// NewLender lends the model that model reaches, or fails with ErrNotLending
// or ErrStopped; busy hears when a borrowed call starts and ends.
func NewLender(model func() (*http.Client, error), busy func(bool)) *Lender {
	return &Lender{model: model, busy: busy, gate: make(chan struct{}, 1)}
}

// Routes adds the lent model's API to routes, which the peer server keeps to
// this person's devices. Only chats and the model list pass, none of
// llama-server's other routes, such as those that write files.
func (l *Lender) Routes(routes *http.ServeMux) {
	routes.HandleFunc("POST "+prefix+"/v1/chat/completions", l.serveChat)
	routes.HandleFunc("GET "+prefix+"/v1/models", l.serve)
}

// serveChat passes on one borrowed call at a time.
func (l *Lender) serveChat(w http.ResponseWriter, r *http.Request) {
	if !enter(r.Context(), l.gate, queueWait) {
		http.Error(w, "busy", http.StatusTooManyRequests)
		return
	}
	l.busy(true)
	defer func() {
		<-l.gate
		l.busy(false)
	}()
	r.Body = http.MaxBytesReader(w, r.Body, maxRequest)
	l.serve(w, r)
}

// serve passes r on to the llama-server running the model lent.
func (l *Lender) serve(w http.ResponseWriter, r *http.Request) {
	client, err := l.model()
	if err != nil {
		http.Error(w, err.Error(), statusOf(err))
		return
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme, p.Out.URL.Host = "http", "llama"
			p.Out.URL.Path = strings.TrimPrefix(p.In.URL.Path, prefix)
			p.Out.Header.Del("Authorization")
		},
		Transport:     client.Transport,
		FlushInterval: -1, // each streamed token as it comes
	}
	proxy.ServeHTTP(w, r)
}

// statusOf is the status a refusal goes back with.
func statusOf(err error) int {
	if errors.Is(err, ErrNotLending) {
		return http.StatusForbidden
	}
	return http.StatusServiceUnavailable
}

// enter takes a place in gate, waiting at most wait for one to free up.
func enter(ctx context.Context, gate chan struct{}, wait time.Duration) bool {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case gate <- struct{}{}:
		return true
	case <-timer.C:
	case <-ctx.Done():
	}
	return false
}
