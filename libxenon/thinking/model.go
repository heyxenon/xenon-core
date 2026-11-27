package thinking

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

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
	return append(usable, localModels...)
}

// find looks c.Model up in catwalk: an account's model under the catwalk
// provider that lists its models.
func find(c Config) (catwalk.Provider, catwalk.Model, error) {
	m := c.Model
	provider := m.Provider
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
	if key == "" {
		// ADK would fall back to OPENAI_API_KEY or ANTHROPIC_API_KEY from the environment.
		return nil, nil, &words.Word{Key: "model.key_missing"}
	}
	url := p.APIEndpoint
	if strings.HasPrefix(url, "$") {
		url = "" // ADK's default
	}
	client := &http.Client{Transport: waitForHeaders(c)}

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

// waitForHeaders is a transport that waits WaitSeconds at most for a reply's
// headers: a long reply keeps streaming.
func waitForHeaders(c Config) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = time.Duration(c.WaitSeconds) * time.Second
	return t
}

// openAIThinking asks an OpenAI model to think with c.Effort and show
// summaries of it, if the model takes that effort.
func openAIThinking(c Config, m catwalk.Model) *genai.GenerateContentConfig {
	if !slices.Contains(m.ReasoningEffortLevels(), c.Effort) {
		return nil
	}
	level := genai.ThinkingLevel(strings.ToUpper(c.Effort))
	return &genai.GenerateContentConfig{ThinkingConfig: &genai.ThinkingConfig{IncludeThoughts: true, ThinkingLevel: level}}
}
