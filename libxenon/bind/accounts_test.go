package bind

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"google.golang.org/genai"

	"github.com/heyxenon/xenon/libxenon/internal/nettest"
	"github.com/heyxenon/xenon/libxenon/network"
	"github.com/heyxenon/xenon/libxenon/providers"
	"github.com/heyxenon/xenon/libxenon/thinking"
)

// fakeProvider signs anyone in as a@b.c with the token plan-token, and
// answers "Hello" to a model request that brings it.
func fakeProvider(t *testing.T) providers.Config {
	routes := http.NewServeMux()
	routes.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {"c"}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
	})
	routes.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		claims, _ := json.Marshal(map[string]string{"email": "a@b.c"})
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "plan-token",
			"refresh_token": "refresh",
			"token_type":    "Bearer",
			"expires_in":    3600,
			"id_token":      "header." + base64.RawURLEncoding.EncodeToString(claims) + ".signature",
		})
	})
	routes.HandleFunc("POST /v1/responses", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer plan-token" {
			http.Error(w, "no plan token", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []string{
			`{"type":"response.created","response":{"id":"r1"}}`,
			`{"type":"response.output_text.delta","delta":"Hello"}`,
			`{"type":"response.completed","response":{"id":"r1","status":"completed"}}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", event)
		}
	})
	server := httptest.NewServer(routes)
	t.Cleanup(server.Close)
	return providers.Config{
		ID:     "chatgpt",
		Name:   "ChatGPT",
		SignIn: providers.SignIn{AuthorizeURL: server.URL + "/authorize", TokenURL: server.URL + "/token", ClientID: "xenon", CallbackPath: "/callback"},
		API:    providers.API{BaseURL: server.URL + "/v1", Style: "responses", Catalog: "openai"},
	}
}

// browser follows a sign-in page's redirect back to xenon, and keeps
// secrets in memory.
type browser struct {
	mu      sync.Mutex
	secrets map[string]string
}

func (b *browser) OpenURL(page string) error {
	go http.Get(page)
	return nil
}

func (b *browser) Secret(name string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.secrets[name], nil
}

func (b *browser) SetSecret(name, secret string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.secrets[name] = secret
	return nil
}

// TestModelCallUsesAccount checks that a signed-in account's model, picked
// through the model call with no key, answers with the account's token.
func TestModelCallUsesAccount(t *testing.T) {
	x := join(t, nettest.Control(t), device{Hostname: "mac", State: network.State{Platform: network.MacOS}})
	x.accounts = providers.Open([]providers.Config{fakeProvider(t)}, &browser{secrets: map[string]string{}}, func(providers.Status) {})
	if _, err := x.Call("account.signIn", `{"provider":"chatgpt"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := x.Call("model", `{"provider":"chatgpt","name":"gpt-5.5"}`); err != nil {
		t.Fatal(err)
	}

	agent, err := x.thinker()
	if err != nil {
		t.Fatal(err)
	}
	var reply strings.Builder
	err = agent.Answer(t.Context(), "c1", []thinking.Message{{ID: "m1", Text: "hi"}}, func(parts []*genai.Part) {
		for _, p := range parts {
			reply.WriteString(p.Text)
		}
	})
	if err != nil || reply.String() != "Hello" {
		t.Fatalf("got %q, %v; want the account's model to say Hello", reply.String(), err)
	}
}
