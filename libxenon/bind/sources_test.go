package bind

import (
	"slices"
	"testing"

	"charm.land/catwalk/v3/pkg/catwalk"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/providers"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

func TestSourcesOf(t *testing.T) {
	h := have{
		accounts: []providers.Status{{Provider: "chatgpt", Name: "ChatGPT", Email: "me@example.com"}},
		keyed:    []catwalk.Provider{{ID: "anthropic", Name: "Anthropic"}},
		local:    []catwalk.Model{{ID: "stand-in:Q4_0", Name: "Stand-in"}},
	}
	downloaded := h
	used := h
	used.last = map[string]string{"anthropic": "claude-y", "chatgpt": "gpt-5.5"}
	downloaded.downloaded = []catwalk.Model{{ID: "stand-in:Q4_0", Name: "Stand-in"}, {ID: "stand-in:Q8_0", Name: "Stand-in 8"}}
	chatgpt := source{ID: "account:chatgpt", Kind: "account", Provider: "chatgpt", Name: "ChatGPT", Email: "me@example.com", State: "ready"}
	anthropic := source{ID: "cloud:anthropic", Kind: "cloud", Provider: "anthropic", Name: "Anthropic", State: "ready"}
	q8 := source{ID: "local:stand-in:Q8_0", Kind: "local", Provider: "local", Name: "Stand-in 8", Model: "stand-in:Q8_0", State: "ready"}
	for _, c := range []struct {
		name string
		have *have
		use  using
		want []source
	}{{
		name: "nothing chosen",
		want: []source{chatgpt, anthropic},
	}, {
		name: "models downloaded here, one in use and stopped",
		have: &downloaded,
		use:  using{model: thinking.Model{Provider: "local", Name: "stand-in:Q4_0"}, state: "stopped"},
		want: []source{chatgpt, anthropic, {ID: "local:stand-in:Q4_0", Kind: "local", Provider: "local", Name: "Stand-in", Model: "stand-in:Q4_0", State: "stopped", InUse: true}, q8},
	}, {
		name: "the models an account and a provider used last",
		have: &used,
		want: []source{
			{ID: "account:chatgpt", Kind: "account", Provider: "chatgpt", Name: "ChatGPT", Email: "me@example.com", Model: "gpt-5.5", State: "ready"},
			{ID: "cloud:anthropic", Kind: "cloud", Provider: "anthropic", Name: "Anthropic", Model: "claude-y", State: "ready"},
		},
	}, {
		name: "an account's model",
		use:  using{model: thinking.Model{Provider: "chatgpt", Name: "gpt-5.5"}, state: "ready"},
		want: []source{{ID: "account:chatgpt", Kind: "account", Provider: "chatgpt", Name: "ChatGPT", Email: "me@example.com", Model: "gpt-5.5", State: "ready", InUse: true}, anthropic},
	}, {
		name: "a keyed provider's model that failed",
		use:  using{model: thinking.Model{Provider: "anthropic", Name: "claude-x", Key: "secret"}, state: "failed", why: "bad key"},
		want: []source{chatgpt, {ID: "cloud:anthropic", Kind: "cloud", Provider: "anthropic", Name: "Anthropic", Model: "claude-x", State: "failed", Why: "bad key", InUse: true}},
	}, {
		name: "a model of a provider without a saved key",
		use:  using{model: thinking.Model{Provider: "openai", Name: "gpt-x"}, state: "ready"},
		want: []source{chatgpt, anthropic, {ID: "cloud:gpt-x", Kind: "cloud", Provider: "openai", Name: "gpt-x", Model: "gpt-x", State: "ready", InUse: true}},
	}, {
		name: "a model on this device, downloading",
		use:  using{model: thinking.Model{Provider: "local", Name: "stand-in:Q4_0"}, state: "starting", downloaded: 37},
		want: []source{chatgpt, anthropic, {ID: "local:stand-in:Q4_0", Kind: "local", Provider: "local", Name: "Stand-in", Model: "stand-in:Q4_0", State: "starting", InUse: true, Downloaded: 37, NotDownloaded: true}},
	}} {
		if c.have == nil {
			c.have = &h
		}
		if got := sourcesOf(*c.have, c.use); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

// A model on this device is starting, with how far it downloaded, stopped,
// or failed with why.
func TestInUseOnThisDevice(t *testing.T) {
	m := thinking.Model{Provider: "local", Name: "stand-in:Q4_0"}
	for _, c := range []struct {
		why  error
		want using
	}{
		{nil, using{model: m, state: "ready"}},
		{wordStarting, using{model: m, state: "starting"}},
		{&words.Word{Key: "model.downloading", Args: words.Args{"percent": 37}}, using{model: m, state: "starting", downloaded: 37}},
		{wordStopped, using{model: m, state: "stopped"}},
		{&words.Word{Key: "model.crashed"}, using{model: m, state: "failed", why: `{"word":"model.crashed"}`}},
	} {
		x := &Xenon{model: m, agentErr: c.why}
		if got := x.inUse(); got != c.want {
			t.Errorf("with %v, got %+v, want %+v", c.why, got, c.want)
		}
	}
}
