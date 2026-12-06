package thinking

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/heyxenon/xenon/libxenon/internal/words"
)

func TestEndpointModels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/models" && r.Header.Get("Authorization") == "Bearer good":
			w.Write([]byte(`{"data":[{"id":"qwen"},{"id":"llama"}]}`))
		case r.URL.Path == "/v1/models":
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/anthropic/v1/models" && r.Header.Get("x-api-key") == "good":
			w.Write([]byte(`{"data":[{"id":"claude-x"}]}`))
		case r.URL.Path == "/html/models":
			w.Write([]byte(`<html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	for _, c := range []struct {
		name string
		e    Endpoint
		key  string
		want []string
		word string
	}{
		{"lists models", Endpoint{URL: server.URL + "/v1/", Protocol: OpenAI}, "good", []string{"qwen", "llama"}, ""},
		{"wrong key", Endpoint{URL: server.URL + "/v1", Protocol: OpenAI}, "bad", nil, "model.endpoint_key"},
		{"anthropic path and header", Endpoint{URL: server.URL + "/anthropic", Protocol: Anthropic}, "good", []string{"claude-x"}, ""},
		{"no model list", Endpoint{URL: server.URL + "/other", Protocol: OpenAI}, "", nil, ""},
		{"not an api", Endpoint{URL: server.URL + "/html", Protocol: OpenAI}, "", nil, "model.endpoint_not_api"},
		{"nothing there", Endpoint{URL: "http://127.0.0.1:1", Protocol: OpenAI}, "", nil, "model.endpoint_unreachable"},
	} {
		got, err := c.e.Models(context.Background(), c.key)
		var word *words.Word
		if c.word != "" && (!errors.As(err, &word) || word.Key != c.word) || c.word == "" && err != nil {
			t.Errorf("%s: error %v, want %q", c.name, err, c.word)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// An endpoint's model needs no catalogue entry and no key.
func TestEndpointFindAndKey(t *testing.T) {
	e := Endpoint{Name: "Ollama", URL: "http://localhost:11434/v1", Protocol: OpenAI}
	c := Config{Endpoints: map[string]Endpoint{e.Provider(): e}, Model: Model{Provider: e.Provider(), Name: "anything:7b"}}
	p, m, err := find(c)
	if err != nil || m.ID != "anything:7b" || p.APIEndpoint != e.URL {
		t.Fatalf("find: %+v %+v %v", p, m, err)
	}
	if llm, _, err := modelFor(c, p, m); err != nil || llm == nil {
		t.Errorf("a keyless endpoint should build a client, got %v", err)
	}
}
