package thinking

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"golang.org/x/oauth2"
	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon/libxenon/providers"
)

// TestAccountModel checks that an account's model sends the token and request
// fields, streamed even for a caller that wants the reply whole.
func TestAccountModel(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var asked struct {
			Model  string
			Store  *bool
			Stream bool
		}
		json.NewDecoder(r.Body).Decode(&asked)
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer plan-token" ||
			asked.Model != "gpt-5.5" || asked.Store == nil || *asked.Store || !asked.Stream {
			http.Error(w, fmt.Sprintf("%s %q %+v", r.URL.Path, r.Header.Get("Authorization"), asked), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []string{
			`{"type":"response.created","response":{"id":"r1"}}`,
			`{"type":"response.output_text.delta","delta":"Hel"}`,
			`{"type":"response.output_text.delta","delta":"lo"}`,
			`{"type":"response.completed","response":{"id":"r1","status":"completed"}}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", event)
		}
	}))
	defer backend.Close()

	api := providers.API{
		BaseURL:       backend.URL + "/v1",
		Style:         "responses",
		Catalog:       "openai",
		RequestFields: map[string]any{"store": false},
		StreamOnly:    true,
	}
	c := testConfig()
	c.Model = Model{Provider: "plan", Name: "gpt-5.5"}
	c.Accounts = map[string]Account{"plan": {API: api, Tokens: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "plan-token"})}}
	p, m, err := find(c)
	if err != nil {
		t.Fatal(err)
	}
	llm, _, err := modelFor(c, p, m)
	if err != nil {
		t.Fatal(err)
	}
	ask := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("hi", genai.RoleUser)}}
	var replies []string
	for resp, err := range llm.GenerateContent(t.Context(), ask, false) {
		if err != nil {
			t.Fatal(err)
		}
		replies = append(replies, resp.Content.Parts[0].Text)
	}
	if len(replies) != 1 || replies[0] != "Hello" {
		t.Fatalf("got %q, want the whole reply once", replies)
	}

	offered := AccountProvider(providers.Config{ID: "plan", API: api}, []string{"gpt-5.5", "a-model-catwalk-doesnt-know"})
	if len(offered.Models) != 1 || offered.Models[0].ID != "gpt-5.5" {
		t.Fatalf("listed %v, want only gpt-5.5", offered.Models)
	}
}
