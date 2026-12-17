package thinking

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"syscall"
	"testing"

	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/anthropicmodel"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

// flaky fails each call with the next of fails, then replies "ok".
type flaky struct {
	fails []error
	calls int
}

func (*flaky) Name() string { return "flaky" }

func (*flaky) Capabilities() model.Capabilities { return model.Capabilities{} }

func (f *flaky) GenerateContent(context.Context, *model.LLMRequest, bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		f.calls++
		if f.calls <= len(f.fails) {
			yield(nil, f.fails[f.calls-1])
			return
		}
		yield(&model.LLMResponse{Content: genai.NewContentFromText("ok", genai.RoleModel)}, nil)
	}
}

func lastReply(llm model.LLM) (string, error) {
	for resp, err := range (retried{llm}).GenerateContent(context.Background(), &model.LLMRequest{}, true) {
		if err != nil {
			return "", err
		}
		return resp.Content.Parts[0].Text, nil
	}
	return "", nil
}

// A connection reset mid-reply is retried; a refusal isn't, and says the
// provider's words rather than the client's.
func TestRetried(t *testing.T) {
	reset := fmt.Errorf("anthropicmodel: request failed: %w", syscall.ECONNRESET)
	got, err := lastReply(&flaky{fails: []error{reset}})
	if err != nil || got != "ok" {
		t.Fatalf("after a reset, got %q, %v", got, err)
	}

	refused := &flaky{fails: []error{&anthropicmodel.APIError{StatusCode: 400, Message: "credit balance too low", Err: anthropicmodel.ErrBadRequest}}}
	_, err = lastReply(refused)
	var said *words.Word
	if !errors.As(err, &said) || said.Key != "chat.model_said" || said.Args["why"] != "credit balance too low" || refused.calls != 1 {
		t.Fatalf("a refusal called %d times and ended with %v", refused.calls, err)
	}
}
