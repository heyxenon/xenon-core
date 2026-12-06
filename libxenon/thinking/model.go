package thinking

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"charm.land/catwalk/v3/pkg/catwalk"
	"charm.land/catwalk/v3/pkg/embedded"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/anthropicmodel"
	"google.golang.org/adk/v2/model/openaimodel"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon/libxenon/internal/words"
)

// Models returns the catwalk providers we can call: those that take an API
// key and have a known endpoint.
func Models() []catwalk.Provider {
	var usable []catwalk.Provider
	for _, p := range embedded.GetAll() {
		// catwalk uses env placeholders for some endpoints; only Anthropic's
		// and OpenAI's match ADK's defaults.
		known := !strings.HasPrefix(p.APIEndpoint, "$") ||
			p.ID == catwalk.InferenceProviderAnthropic || p.ID == catwalk.InferenceProviderOpenAI
		if p.APIKey != "" && known {
			usable = append(usable, p)
		}
	}
	return usable
}

// find looks c.Model up in catwalk: an account's model under the catwalk
// provider that lists its models.
func find(c Config) (catwalk.Provider, catwalk.Model, error) {
	m := c.Model
	provider := m.Provider
	if e, ok := c.Endpoints[provider]; ok {
		p, known := e.catalog(m.Name)
		return p, known, nil
	}
	if a, ok := c.Accounts[provider]; ok {
		provider = a.Catalog
	}
	for _, p := range Models() {
		if string(p.ID) != provider {
			continue
		}
		for _, known := range p.Models {
			if known.ID == m.Name {
				return p, known, nil
			}
		}
	}
	return catwalk.Provider{}, catwalk.Model{}, &words.Word{Key: "model.unknown", Args: words.Args{"model": m.Name}}
}

// modelFor builds the ADK client for m and the request config to use with it.
func modelFor(c Config, p catwalk.Provider, m catwalk.Model) (model.LLM, *genai.GenerateContentConfig, error) {
	if a, ok := c.Accounts[c.Model.Provider]; ok {
		return accountModel(c, a, m)
	}
	key := strings.TrimSpace(c.Model.Key)
	if _, own := c.Endpoints[c.Model.Provider]; own && key == "" {
		key = keyless // a server on this network often wants none
	}
	if key == "" {
		// ADK would fall back to OPENAI_API_KEY or ANTHROPIC_API_KEY from the environment.
		return nil, nil, &words.Word{Key: "model.key_missing"}
	}
	url := p.APIEndpoint
	if strings.HasPrefix(url, "$") {
		url = "" // ADK's default
	}
	client := &http.Client{Transport: bounded(c)}

	switch api := m.EffectiveType(p.Type); api {
	case catwalk.TypeMessages:
		cc := anthropicmodel.ClientConfig{
			APIKey:      key,
			BaseURL:     url,
			HTTPClient:  client,
			MaxTokens:   int(m.DefaultMaxTokens),
			PromptCache: &anthropicmodel.PromptCacheConfig{}, // off by default in ADK
		}
		if slices.Contains(m.ReasoningEffortLevels(), c.Effort) {
			cc.Effort = anthropicmodel.Effort(c.Effort)
		}
		var gen *genai.GenerateContentConfig
		if m.CanReason() {
			// Adaptive thinking, with summaries returned.
			gen = &genai.GenerateContentConfig{ThinkingConfig: &genai.ThinkingConfig{ThinkingBudget: genai.Ptr[int32](-1)}}
		}
		llm, err := anthropicmodel.NewModel(context.Background(), m.ID, cc)
		return llm, gen, err
	case catwalk.TypeResponses, catwalk.TypeCompletions:
		oc := &openaimodel.ClientConfig{APIKey: key, BaseURL: url, HTTPClient: client, API: openaimodel.APIResponses}
		if api == catwalk.TypeCompletions {
			oc.API = openaimodel.APIChatCompletions
		}
		llm, err := openaimodel.NewModel(context.Background(), m.ID, oc)
		return llm, openAIThinking(c, m), err
	}
	return nil, nil, fmt.Errorf("unsupported API type %q", p.Type)
}

// keyless stands in for the key of a server that wants none, as the clients refuse an empty one.
const keyless = "none"

// openAIThinking asks an OpenAI model to think with c.Effort and show
// summaries of it, if the model takes that effort.
func openAIThinking(c Config, m catwalk.Model) *genai.GenerateContentConfig {
	if !slices.Contains(m.ReasoningEffortLevels(), c.Effort) {
		return nil
	}
	level := genai.ThinkingLevel(strings.ToUpper(c.Effort))
	return &genai.GenerateContentConfig{ThinkingConfig: &genai.ThinkingConfig{IncludeThoughts: true, ThinkingLevel: level}}
}
