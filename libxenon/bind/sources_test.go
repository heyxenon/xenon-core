package bind

import (
	"slices"
	"testing"

	"github.com/heyxenon/xenon/libxenon/thinking"
)

func TestSourcesOf(t *testing.T) {
	downloaded := []string{"a/small:Q4", "b/big:Q8"}
	for _, c := range []struct {
		name string
		use  inUse
		want []source
	}{{
		name: "nothing chosen",
		want: []source{
			{ID: "local:a/small:Q4", Kind: "local", Provider: "local", Name: "a/small:Q4", Model: "a/small:Q4", State: "ready"},
			{ID: "local:b/big:Q8", Kind: "local", Provider: "local", Name: "b/big:Q8", Model: "b/big:Q8", State: "ready"},
		},
	}, {
		name: "a downloaded model loading",
		use:  inUse{model: thinking.Model{Provider: thinking.Local, Name: "b/big:Q8"}, state: "loading"},
		want: []source{
			{ID: "local:a/small:Q4", Kind: "local", Provider: "local", Name: "a/small:Q4", Model: "a/small:Q4", State: "ready"},
			{ID: "local:b/big:Q8", Kind: "local", Provider: "local", Name: "b/big:Q8", Model: "b/big:Q8", State: "loading", InUse: true},
		},
	}, {
		name: "a cloud model that failed",
		use:  inUse{model: thinking.Model{Provider: "anthropic", Name: "claude-x", Key: "secret"}, state: "failed", why: "bad key"},
		want: []source{
			{ID: "local:a/small:Q4", Kind: "local", Provider: "local", Name: "a/small:Q4", Model: "a/small:Q4", State: "ready"},
			{ID: "local:b/big:Q8", Kind: "local", Provider: "local", Name: "b/big:Q8", Model: "b/big:Q8", State: "ready"},
			{ID: "cloud:claude-x", Kind: "cloud", Provider: "anthropic", Name: "claude-x", Model: "claude-x", State: "failed", Why: "bad key", InUse: true},
		},
	}, {
		name: "a local model still downloading",
		use:  inUse{model: thinking.Model{Provider: thinking.Local, Name: "c/new:Q4"}, state: "loading"},
		want: []source{
			{ID: "local:a/small:Q4", Kind: "local", Provider: "local", Name: "a/small:Q4", Model: "a/small:Q4", State: "ready"},
			{ID: "local:b/big:Q8", Kind: "local", Provider: "local", Name: "b/big:Q8", Model: "b/big:Q8", State: "ready"},
			{ID: "local:c/new:Q4", Kind: "local", Provider: "local", Name: "c/new:Q4", Model: "c/new:Q4", State: "loading", InUse: true},
		},
	}} {
		if got := sourcesOf(downloaded, c.use); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
