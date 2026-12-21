package lend

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// providerPrefix starts the provider of a borrowed model, e.g. "device:laptop".
const providerPrefix = "device:"

// Provider is the provider of the model device lends.
func Provider(device string) string { return providerPrefix + device }

// DeviceOf is the device that lends the model of provider, if it is one.
func DeviceOf(provider string) (string, bool) {
	return strings.CutPrefix(provider, providerPrefix)
}

// Client reaches the model device lends as if it were llama-server on this
// device, at http://llama/v1, through this person's network.
func Client(node func() (*network.Node, error), device string) *http.Client {
	return &http.Client{Transport: borrowed{func() (peer, error) {
		n, err := node()
		if err != nil {
			return peer{label: device}, err
		}
		state := n.StateOf(device)
		return peer{
			label:   n.Label(device),
			online:  state.Platform != "", // its link is open
			lent:    state.Lends,
			changed: n.Changed(),
			url:     n.URL(device, prefix),
			next:    n.HTTPClient().Transport,
		}, nil
	}}}
}

// peer is the lender as a borrowed call reaches it.
type peer struct {
	label   string
	online  bool
	lent    network.Lent
	changed <-chan struct{} // closed at the next change of a device's state
	url     string          // where its lent model's API is
	next    http.RoundTripper
}

// asking counts this device's borrowed calls still answering.
var asking atomic.Int32

// Asking tells whether one of this device's borrowed calls is still answering,
// so a lender busy now is busy with it.
func Asking() bool { return asking.Load() > 0 }

// borrowed sends a model call to the lender, and turns how it fails into
// the words the person reads.
type borrowed struct{ reach func() (peer, error) }

func (b borrowed) RoundTrip(r *http.Request) (*http.Response, error) {
	p, err := b.reach()
	if err != nil || !p.online {
		closeBody(r)
		return nil, said("chat.offline", p.label)
	}
	out := r.Clone(r.Context())
	if out.URL, err = url.Parse(p.url + r.URL.Path); err != nil {
		closeBody(r)
		return nil, err
	}
	out.Host = ""
	resp, err := p.next.RoundTrip(out)
	switch {
	case err != nil && r.Context().Err() != nil:
		return nil, err
	case err != nil:
		return nil, said("chat.offline", p.label)
	}
	if key := refusals[resp.StatusCode]; key != "" {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		resp.Body.Close()
		if w := words.Of(strings.TrimSpace(string(body))); w != nil {
			return nil, w // the lender's network refused before its model was asked
		}
		return nil, said(key, p.label)
	}
	asking.Add(1)
	done := sync.OnceFunc(func() { asking.Add(-1) })
	resp.Body = &cutBody{ReadCloser: resp.Body, ctx: r.Context(), cut: b.cut, done: done}
	return resp, nil
}

// stateWait is how long a cut reply waits for the lender's state, which
// can come just after the cut.
var stateWait = 2 * time.Second

// cut is the word for a reply cut short: the model stopped, when the lender
// says so, else the lender went away.
func (b borrowed) cut() error {
	p, err := b.reach()
	if err == nil && p.online && p.lent.State == "ready" {
		select {
		case <-p.changed:
		case <-time.After(stateWait):
		}
		p, err = b.reach()
	}
	if err == nil && p.online && p.lent.State != "ready" {
		return said("model.stopped_on", p.label)
	}
	return said("chat.away", p.label)
}

// refusals are the words for the lender's answers that no model gave.
var refusals = map[int]string{
	http.StatusForbidden:          "model.not_lent",
	http.StatusServiceUnavailable: "model.stopped_on",
	http.StatusTooManyRequests:    "model.busy_on",
}

func said(key, device string) *words.Word {
	return &words.Word{Key: key, Args: words.Args{"device": device}}
}

func closeBody(r *http.Request) {
	if r.Body != nil {
		r.Body.Close()
	}
}

// cutBody is a reply that says why it broke off.
type cutBody struct {
	io.ReadCloser
	ctx  context.Context
	cut  func() error
	done func()
}

func (b *cutBody) Close() error {
	b.done()
	return b.ReadCloser.Close()
}

func (b *cutBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && b.ctx.Err() == nil {
		err = b.cut()
	}
	return n, err
}
