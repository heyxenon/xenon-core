package thinking

import (
	"context"
	"fmt"
	"iter"
	"net/http"
	"slices"

	"charm.land/catwalk/v3/pkg/catwalk"
	"github.com/openai/openai-go/v3/option"
	"golang.org/x/oauth2"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/openaimodel"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon/libxenon/providers"
)

// Account calls a provider's models with the person's sign-in to their
// subscription account, instead of an API key.
type Account struct {
	providers.API
	Tokens oauth2.TokenSource // access tokens, renewed as needed
}

// AccountProvider lists the offered models that catwalk knows, whose context
// windows are known, as a provider that needs no key.
func AccountProvider(p providers.Config, offered []string) catwalk.Provider {
	listed := catwalk.Provider{ID: catwalk.InferenceProvider(p.ID), Name: p.Name, Type: catwalk.Type(p.API.Style)}
	for _, catalog := range Models() {
		if string(catalog.ID) != p.API.Catalog {
			continue
		}
		for _, m := range catalog.Models {
			if slices.Contains(offered, m.ID) {
				listed.Models = append(listed.Models, m)
			}
		}
	}
	return listed
}

// accountModel calls m through account a: its API, with its access token
// in place of a key.
func accountModel(c Config, a Account, m catwalk.Model) (model.LLM, *genai.GenerateContentConfig, error) {
	api := openaimodel.APIResponses
	switch catwalk.Type(a.Style) {
	case catwalk.TypeResponses:
	case catwalk.TypeCompletions:
		api = openaimodel.APIChatCompletions
	default:
		return nil, nil, fmt.Errorf("an account can't call the %q API", a.Style)
	}
	var options []option.RequestOption
	for field, value := range a.RequestFields {
		options = append(options, option.WithJSONSet(field, value))
	}
	// The transport sets the token as the Authorization header, over any
	// key openai-go finds in the environment.
	signedIn := &http.Client{Transport: &oauth2.Transport{Source: a.Tokens, Base: waitForHeaders(c)}}
	llm, err := openaimodel.NewModel(context.Background(), m.ID, &openaimodel.ClientConfig{
		BaseURL:    a.BaseURL,
		HTTPClient: signedIn,
		API:        api,
		Options:    options,
	})
	if err != nil {
		return nil, nil, err
	}
	if a.StreamOnly {
		llm = alwaysStreamed{llm}
	}
	return llm, openAIThinking(c, m), nil
}

// alwaysStreamed asks for every reply as a stream, so a caller that wants it
// whole, such as compaction, gets only the last response, which holds all of
// it.
type alwaysStreamed struct{ model.LLM }

func (s alwaysStreamed) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		for resp, err := range s.LLM.GenerateContent(ctx, req, true) {
			if !stream && err == nil && resp.Partial {
				continue
			}
			if !yield(resp, err) {
				return
			}
		}
	}
}
