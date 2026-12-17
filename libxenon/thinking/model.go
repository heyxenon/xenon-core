package thinking

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"

	"charm.land/catwalk/v3/pkg/catwalk"
	"charm.land/catwalk/v3/pkg/embedded"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/anthropicmodel"
	"google.golang.org/adk/v2/model/openaimodel"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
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
		if p.ID == catwalk.InferenceProviderAnthropic && keepsThinking(m.ID) {
			cc.RequestOptions = []option.RequestOption{keptThinking}
		}
		llm, err := anthropicmodel.NewModel(context.Background(), m.ID, cc)
		if err != nil {
			return nil, nil, err
		}
		// Compaction's summary asks for a whole reply, which the SDK refuses at a large max_tokens.
		return alwaysStreamed{llm}, gen, nil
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

// keptThinking has Claude drop thoughts whose history changed, as a turn
// merged in from another device changes it, instead of refusing the whole
// chat.
var keptThinking = option.WithMiddleware(func(r *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	if r.Body == nil {
		return next(r)
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	if kind := gjson.GetBytes(body, "thinking.type"); kind.String() != "between_tools" {
		if !kind.Exists() {
			body, _ = sjson.SetBytes(body, "thinking.type", "adaptive") // the summary call sends none
		}
		body, _ = sjson.SetBytes(body, "thinking.block_binding.prefix_mismatch_behavior", "drop_block")
		r.Header.Add("anthropic-beta", "thinking-binding-controls-2026-08-01")
	}
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	resp, err := next(r)
	if err == nil {
		resp.Body = &droppedThoughts{ReadCloser: resp.Body}
	}
	return resp, err
})

// thoughtDropped is how Claude's reply, in its start, tells of a thought it
// dropped. Only a reply's own field has it with bare quotes.
var thoughtDropped = []byte(`"thinking_dropped"`)

// droppedThoughts logs when Claude dropped thoughts, which should happen
// only for turns merged in from another device after a network cut: any
// other drop is history that changed, which no turn should do.
type droppedThoughts struct {
	io.ReadCloser
	read   []byte // the reply's start, until it tells
	logged bool
}

func (d *droppedThoughts) Read(p []byte) (int, error) {
	n, err := d.ReadCloser.Read(p)
	if !d.logged && len(d.read) < 1<<16 { // the reply's start comes first
		d.read = append(d.read, p[:n]...)
		if bytes.Contains(d.read, thoughtDropped) {
			log.Printf("thinking: Claude dropped thoughts whose history changed")
			d.logged = true
		}
	}
	return n, err
}

// keepsThinking reports whether model checks that a replayed thought's history
// is unchanged, which only these Claude models do.
func keepsThinking(model string) bool {
	// By ID, as catwalk doesn't say which models check it.
	for _, prefix := range []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-fable-5-1", "claude-fable-5-2", "claude-mythos-5-1", "claude-mythos-5-2"} {
		if strings.HasPrefix(model, prefix) {
			return true
		}
	}
	return false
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
