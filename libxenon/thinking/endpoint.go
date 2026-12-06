package thinking

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"charm.land/catwalk/v3/pkg/catwalk"

	"github.com/heyxenon/xenon/libxenon/internal/words"
)

// Endpoint is a server the person runs or rents that speaks the OpenAI or
// Anthropic API, such as Ollama or LM Studio. Its key, if any, is kept apart.
type Endpoint struct {
	Name     string `json:"name"`
	URL      string `json:"url"`      // the base, such as http://localhost:11434/v1
	Protocol string `json:"protocol"` // "openai" or "anthropic"
	Model    string `json:"model"`    // the model it answers with
}

// Protocols an endpoint can speak.
const (
	OpenAI    = "openai"
	Anthropic = "anthropic"
)

// endpointWindow is what an endpoint's model is assumed to hold: servers
// rarely say, and a small guess would strip the model of tools.
const endpointWindow = 128000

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
	url, headers := strings.TrimRight(e.URL, "/")+"/models", map[string]string{}
	if e.Protocol == Anthropic {
		url = strings.TrimRight(e.URL, "/") + "/v1/models"
		headers["x-api-key"], headers["anthropic-version"] = key, "2023-06-01"
	} else if key != "" {
		headers["Authorization"] = "Bearer " + key
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, &words.Word{Key: "model.endpoint_url", Args: words.Args{"url": e.URL}}
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, &words.Word{Key: "model.endpoint_unreachable", Args: words.Args{"url": e.URL}}
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, &words.Word{Key: "model.endpoint_key"}
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return nil, nil
	default:
		return nil, &words.Word{Key: "model.endpoint_refused", Args: words.Args{"status": resp.StatusCode}}
	}
	var listed struct{ Data []struct{ ID string } }
	if json.NewDecoder(resp.Body).Decode(&listed) != nil {
		return nil, &words.Word{Key: "model.endpoint_not_api", Args: words.Args{"url": e.URL}}
	}
	var ids []string
	for _, m := range listed.Data {
		ids = append(ids, m.ID)
	}
	return ids, nil
}
