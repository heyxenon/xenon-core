package thinking

import (
	"cmp"
	"context"
	"errors"
	"io"
	"iter"
	"net"
	"net/http"

	"github.com/openai/openai-go/v3/option"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/openaimodel"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/thinking/local"
)

// Local returns an Agent for c.Model, which s runs on this device.
func Local(c Config, s *local.Server) (*Agent, error) {
	return localAgent(c, s.Client(), s.Window)
}

// Borrowed returns an Agent for c.Model, which another device runs and
// client reaches as if it were llama-server here; it holds window tokens.
// The turn and its tools stay on this device. No retries: client already
// says why a call failed, and a retry would only wait out a busy lender again.
func Borrowed(c Config, client *http.Client, window int) (*Agent, error) {
	return localAgent(c, client, window, option.WithMaxRetries(0))
}

// localAgent answers with the llama-server client reaches, whose model
// holds window tokens.
func localAgent(c Config, client *http.Client, window int, opts ...option.RequestOption) (*Agent, error) {
	captures := *client // through which Request keeps a turn's body instead of sending it
	captures.Transport = capture{cmp.Or(client.Transport, http.DefaultTransport)}
	llm, err := openaimodel.NewModel(context.Background(), c.Model.Name, &openaimodel.ClientConfig{
		// Any key: llama-server asks for none, and an empty one would send OPENAI_API_KEY from the environment.
		APIKey: "none", BaseURL: "http://llama/v1", HTTPClient: &captures, API: openaimodel.APIChatCompletions, Options: opts,
	})
	if err != nil {
		return nil, err
	}
	// Small models can repeat themselves until the window fills; cap the reply.
	gen := &genai.GenerateContentConfig{MaxOutputTokens: int32(min(1024, window/4))}
	return newAgent(c, gone{llm}, gen, window, personaSmall)
}

var errGone = &words.Word{Key: "chat.model_gone"}

// gone is a model on this device, whose broken connection means its
// llama-server ended while it answered.
type gone struct{ model.LLM }

func (g gone) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		for resp, err := range g.LLM.GenerateContent(ctx, req, stream) {
			var dial *net.OpError
			if ctx.Err() == nil && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &dial)) {
				err = errGone
			}
			if !yield(resp, err) {
				return
			}
		}
	}
}
