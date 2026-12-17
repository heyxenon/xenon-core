package thinking

import (
	"context"
	"iter"
	"slices"
	"testing"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon-core/libxenon/providers"
)

// streamer streams "Hel", "lo", then the whole "Hello", and notes whether it
// was asked to stream.
type streamer struct{ streamed bool }

func (*streamer) Name() string { return "streamer" }

func (*streamer) Capabilities() model.Capabilities { return model.Capabilities{} }

func (s *streamer) GenerateContent(_ context.Context, _ *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	s.streamed = stream
	return func(yield func(*model.LLMResponse, error) bool) {
		for _, r := range []*model.LLMResponse{
			{Content: genai.NewContentFromText("Hel", genai.RoleModel), Partial: true},
			{Content: genai.NewContentFromText("lo", genai.RoleModel), Partial: true},
			{Content: genai.NewContentFromText("Hello", genai.RoleModel)},
		} {
			if !yield(r, nil) {
				return
			}
		}
	}
}

// TestAlwaysStreamed checks that a caller that wants the reply whole gets it
// once, from a model asked to stream.
func TestAlwaysStreamed(t *testing.T) {
	inner := &streamer{}
	var replies []string
	for resp, err := range (alwaysStreamed{inner}).GenerateContent(t.Context(), &model.LLMRequest{}, false) {
		if err != nil {
			t.Fatal(err)
		}
		replies = append(replies, resp.Content.Parts[0].Text)
	}
	if !inner.streamed || !slices.Equal(replies, []string{"Hello"}) {
		t.Fatalf("streamed %v and got %q; want a stream and the whole reply once", inner.streamed, replies)
	}
}

// TestAccountProvider checks that an account offers only the models catwalk
// knows, whose context windows are known.
func TestAccountProvider(t *testing.T) {
	offered := AccountProvider(providers.Config{ID: "plan", API: providers.API{Catalog: "openai"}}, []string{"gpt-5.5", "a-model-catwalk-doesnt-know"})
	if len(offered.Models) != 1 || offered.Models[0].ID != "gpt-5.5" {
		t.Fatalf("listed %v, want only gpt-5.5", offered.Models)
	}
}
