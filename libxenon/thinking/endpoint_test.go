package thinking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

func TestEndpointModels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/models" && r.Header.Get("Authorization") == "Bearer good":
			_, _ = w.Write([]byte(`{"data":[{"id":"qwen"},{"id":"llama"}]}`))
		case r.URL.Path == "/v1/models":
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/anthropic/v1/models" && r.Header.Get("x-api-key") == "good":
			_, _ = w.Write([]byte(`{"data":[{"id":"claude-x"}]}`))
		case r.URL.Path == "/html/models":
			_, _ = w.Write([]byte(`<html>`))
		case r.URL.Path == "/other/models":
			w.WriteHeader(http.StatusMethodNotAllowed)
		case r.URL.Path == "/moved/models":
			http.Redirect(w, r, "http://127.0.0.1:1/models", http.StatusFound)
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
		{"wrong address", Endpoint{URL: server.URL + "/nowhere", Protocol: OpenAI}, "", nil, "model.endpoint_not_api"},
		{"a redirect is not followed", Endpoint{URL: server.URL + "/moved", Protocol: OpenAI}, "k", nil, "model.endpoint_refused"},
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

// A keyless server answers over the chat completions API, sent no key header
// of ours, with a model the catalogue doesn't know.
func TestEndpointAnswers(t *testing.T) {
	var asked struct{ Model string }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&asked)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, chunk := range []string{
			`{"id":"1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"Hello from "}}]}`,
			`{"id":"1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"your server."},"finish_reason":"stop"}]}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", chunk)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	e := Endpoint{Name: "Mine", URL: server.URL + "/v1", Protocol: OpenAI}
	c := testConfig()
	c.Endpoints = map[string]Endpoint{e.Provider(): e}
	c.Model = Model{Provider: e.Provider(), Name: "tiny:7b"}
	a, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := answer(t, a, Message{ID: "m1", Text: "hi"})
	if err != nil || reply != "Hello from your server." || asked.Model != "tiny:7b" {
		t.Errorf("reply %q, asked %+v, error %v", reply, asked, err)
	}
}
