package thinking

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"charm.land/catwalk/v3/pkg/catwalk"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

// Endpoint is a server the person runs or rents that speaks the OpenAI or
// Anthropic API, such as Ollama or LM Studio. Its key, if any, is kept apart.
type Endpoint struct {
	Name     string `json:"name"`
	URL      string `json:"url"`      // the base, such as http://localhost:11434/v1
	Protocol string `json:"protocol"` // "openai" or "anthropic"
}

// Protocols an endpoint can speak.
const (
	OpenAI    = "openai"
	Anthropic = "anthropic"
)

// endpointWindow is what an endpoint's model is assumed to hold: servers
// rarely say, and a small guess would strip the model of tools.
const endpointWindow = 128000

// maxListing bounds what a server may send as its model list.
const maxListing = 1 << 20

// noRedirects keeps the key from following a redirect to another host.
var noRedirects = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Host is the server's address as errors show it, without any login in the URL.
func (e Endpoint) Host() string {
	u, err := url.Parse(e.URL)
	if err != nil {
		return ""
	}
	return u.Host
}

// Provider is the provider ID of the endpoint's models.
func (e Endpoint) Provider() string { return "endpoint:" + e.Name }

// catalog is the endpoint as catwalk would describe a provider with model.
func (e Endpoint) catalog(model string) (catwalk.Provider, catwalk.Model) {
	api := catwalk.TypeCompletions
	if e.Protocol == Anthropic {
		api = catwalk.TypeMessages
	}
	m := catwalk.Model{ID: model, Name: model, ContextWindow: endpointWindow, DefaultMaxTokens: 16384}
	return catwalk.Provider{ID: catwalk.InferenceProvider(e.Provider()), Name: e.Name, Type: api, APIEndpoint: e.URL, Models: []catwalk.Model{m}}, m
}

// Models lists the models the endpoint offers, or nil when it doesn't list
// any. It fails with a word for a URL that isn't a server of e.Protocol or a
// key it refuses.
func (e Endpoint) Models(ctx context.Context, key string) ([]string, error) {
	listURL, headers := strings.TrimRight(e.URL, "/")+"/models", map[string]string{}
	if e.Protocol == Anthropic {
		listURL = strings.TrimRight(e.URL, "/") + "/v1/models"
		headers["x-api-key"], headers["anthropic-version"] = key, "2023-06-01"
	} else if key != "" {
		headers["Authorization"] = "Bearer " + key
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return nil, &words.Word{Key: "model.endpoint_url"}
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := noRedirects.Do(req)
	if err != nil {
		return nil, &words.Word{Key: "model.endpoint_unreachable", Args: words.Args{"server": e.Host()}}
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, &words.Word{Key: "model.endpoint_key"}
	case http.StatusNotFound:
		return nil, &words.Word{Key: "model.endpoint_not_api", Args: words.Args{"server": e.Host()}}
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return nil, nil
	default:
		return nil, &words.Word{Key: "model.endpoint_refused", Args: words.Args{"status": resp.StatusCode}}
	}
	var listed struct{ Data []struct{ ID string } }
	if json.NewDecoder(io.LimitReader(resp.Body, maxListing)).Decode(&listed) != nil {
		return nil, &words.Word{Key: "model.endpoint_not_api", Args: words.Args{"server": e.Host()}}
	}
	var ids []string
	for _, m := range listed.Data {
		ids = append(ids, m.ID)
	}
	return ids, nil
}
