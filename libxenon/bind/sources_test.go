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
		downloaded: []string{"a/small:Q4"},
		accounts:   []providers.Status{{Provider: "chatgpt", Name: "ChatGPT", Email: "me@example.com"}},
		keyed:      []catwalk.Provider{{ID: "anthropic", Name: "Anthropic"}},
	}
	small := source{ID: "local:a/small:Q4", Kind: "local", Provider: "local", Name: "a/small:Q4", Model: "a/small:Q4", State: "ready"}
	chatgpt := source{ID: "account:chatgpt", Kind: "account", Provider: "chatgpt", Name: "ChatGPT", Email: "me@example.com", State: "ready"}
	anthropic := source{ID: "cloud:anthropic", Kind: "cloud", Provider: "anthropic", Name: "Anthropic", State: "ready"}
	for _, c := range []struct {
		name string
		use  inUse
		want []source
	}{{
		name: "nothing chosen",
		want: []source{small, chatgpt, anthropic},
	}, {
		name: "a downloaded model loading",
		use:  inUse{model: thinking.Model{Provider: thinking.Local, Name: "a/small:Q4"}, state: "loading"},
		want: []source{{ID: "local:a/small:Q4", Kind: "local", Provider: "local", Name: "a/small:Q4", Model: "a/small:Q4", State: "loading", InUse: true}, chatgpt, anthropic},
	}, {
		name: "an account's model",
		use:  inUse{model: thinking.Model{Provider: "chatgpt", Name: "gpt-5.5"}, state: "ready"},
		want: []source{small, {ID: "account:chatgpt", Kind: "account", Provider: "chatgpt", Name: "ChatGPT", Email: "me@example.com", Model: "gpt-5.5", State: "ready", InUse: true}, anthropic},
	}, {
		name: "a keyed provider's model that failed",
		use:  inUse{model: thinking.Model{Provider: "anthropic", Name: "claude-x", Key: "secret"}, state: "failed", why: "bad key"},
		want: []source{small, chatgpt, {ID: "cloud:anthropic", Kind: "cloud", Provider: "anthropic", Name: "Anthropic", Model: "claude-x", State: "failed", Why: "bad key", InUse: true}},
	}, {
		name: "a local model still downloading",
		use:  inUse{model: thinking.Model{Provider: thinking.Local, Name: "c/new:Q4"}, state: "loading"},
		want: []source{small, chatgpt, anthropic, {ID: "local:c/new:Q4", Kind: "local", Provider: "local", Name: "c/new:Q4", Model: "c/new:Q4", State: "loading", InUse: true}},
	}} {
		if got := sourcesOf(h, c.use); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
