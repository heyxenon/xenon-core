package bind

import (
	"slices"
	"testing"

	"charm.land/catwalk/v3/pkg/catwalk"

	"github.com/heyxenon/xenon/libxenon/providers"
	"github.com/heyxenon/xenon/libxenon/thinking"
)

func TestSourcesOf(t *testing.T) {
	h := have{
		accounts: []providers.Status{{Provider: "chatgpt", Name: "ChatGPT", Email: "me@example.com"}},
		keyed:    []catwalk.Provider{{ID: "anthropic", Name: "Anthropic"}},
	}
	chatgpt := source{ID: "account:chatgpt", Kind: "account", Provider: "chatgpt", Name: "ChatGPT", Email: "me@example.com", State: "ready"}
	anthropic := source{ID: "cloud:anthropic", Kind: "cloud", Provider: "anthropic", Name: "Anthropic", State: "ready"}
	for _, c := range []struct {
		name string
		use  inUse
		want []source
	}{{
		name: "nothing chosen",
		want: []source{chatgpt, anthropic},
	}, {
		name: "an account's model",
		use:  inUse{model: thinking.Model{Provider: "chatgpt", Name: "gpt-5.5"}, state: "ready"},
		want: []source{{ID: "account:chatgpt", Kind: "account", Provider: "chatgpt", Name: "ChatGPT", Email: "me@example.com", Model: "gpt-5.5", State: "ready", InUse: true}, anthropic},
	}, {
		name: "a keyed provider's model that failed",
		use:  inUse{model: thinking.Model{Provider: "anthropic", Name: "claude-x", Key: "secret"}, state: "failed", why: "bad key"},
		want: []source{chatgpt, {ID: "cloud:anthropic", Kind: "cloud", Provider: "anthropic", Name: "Anthropic", Model: "claude-x", State: "failed", Why: "bad key", InUse: true}},
	}, {
		name: "a model of a provider without a saved key",
		use:  inUse{model: thinking.Model{Provider: "openai", Name: "gpt-x"}, state: "ready"},
		want: []source{chatgpt, anthropic, {ID: "cloud:gpt-x", Kind: "cloud", Provider: "openai", Name: "gpt-x", Model: "gpt-x", State: "ready", InUse: true}},
	}} {
		if got := sourcesOf(h, c.use); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
