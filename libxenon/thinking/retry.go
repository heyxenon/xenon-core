package thinking

import (
	"context"
	"errors"
	"io"
	"iter"
	"log"
	"net"
	"net/http"
	"syscall"
	"time"

	"github.com/openai/openai-go/v3"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/anthropicmodel"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

// tries bounds the calls retried makes of one request.
const tries = 3

var errUnreachable = &words.Word{Key: "chat.model_unreachable"}

// retried is a model called again, after a pause, when the network or the
// provider fails in passing, as when a connection resets mid-reply. Only
// the model call is made again, never a tool the reply called. The
// client's own retries cover only a reply that hasn't started.
type retried struct{ model.LLM }

func (r retried) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		for try := 1; ; try++ {
			again := false
			for resp, err := range r.LLM.GenerateContent(ctx, req, stream) {
				if err != nil && ctx.Err() == nil {
					log.Printf("thinking: the model call failed on try %d: %v", try, err)
					if again = passing(err) && try < tries; again {
						break
					}
					err = plain(err)
				}
				if !yield(resp, err) {
					return
				}
			}
			if !again {
				return
			}
			select {
			case <-time.After(time.Duration(try) * time.Second):
			case <-ctx.Done():
				yield(nil, ctx.Err())
				return
			}
		}
	}
}

// passing reports whether err is a failure that the same call may not meet
// again: a dropped connection, a timeout, or the provider overloaded or
// failing inside.
func passing(err error) bool {
	var timeout net.Error
	var claude *anthropicmodel.APIError
	var openAI *openai.Error
	switch {
	case errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.ECONNABORTED), errors.Is(err, syscall.EPIPE),
		errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		errors.Is(err, anthropicmodel.ErrOverloaded):
		return true
	case errors.As(err, &timeout) && timeout.Timeout():
		return true
	case errors.As(err, &claude):
		return claude.StatusCode >= http.StatusInternalServerError || claude.Type == "api_error"
	case errors.As(err, &openAI):
		return openAI.StatusCode >= http.StatusInternalServerError
	}
	return false
}

// plain is err as the person reads it: a failure in passing as the model
// out of reach, a provider's refusal by its own message, and anything else
// as it is, which the chat says in plain words.
func plain(err error) error {
	var said *words.Word
	var claude *anthropicmodel.APIError
	var openAI *openai.Error
	switch {
	case errors.As(err, &said):
		return err
	case passing(err):
		return errUnreachable
	case errors.As(err, &claude) && claude.Message != "":
		return &words.Word{Key: "chat.model_said", Args: words.Args{"why": claude.Message}}
	case errors.As(err, &openAI) && openAI.Message != "":
		return &words.Word{Key: "chat.model_said", Args: words.Args{"why": openAI.Message}}
	}
	return err
}
