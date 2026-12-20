package lend

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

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
		return peer{
			label:  n.Label(device),
			online: n.StateOf(device).Platform != "", // its link is open
			url:    n.URL(device, prefix),
			next:   n.HTTPClient().Transport,
		}, nil
	}}}
}

// peer is the lender as a borrowed call reaches it.
type peer struct {
	label  string
	online bool
	url    string // where its lent model's API is
	next   http.RoundTripper
}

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
		resp.Body.Close()
		return nil, said(key, p.label)
	}
	resp.Body = &awayBody{ReadCloser: resp.Body, ctx: r.Context(), away: said("chat.away", p.label)}
	return resp, nil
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

// awayBody is a reply that says the lender went away when it breaks off.
type awayBody struct {
	io.ReadCloser
	ctx  context.Context
	away error
}

func (b *awayBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && b.ctx.Err() == nil {
		err = b.away
	}
	return n, err
}
