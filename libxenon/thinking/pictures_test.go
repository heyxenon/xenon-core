package thinking

import (
	"bytes"
	"context"
	"iter"
	"slices"
	"testing"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/tools"
)

// phoneTools are a phone's tools, whose app answers screen with a picture
// of a clock. "/9j/" is base64 for FF D8 FF, the start of a JPEG.
func phoneTools(t *testing.T) *tools.Tools {
	phone, err := tools.Server(tools.Device{
		Platform: network.Android,
		AppTools: []string{"screen"},
		RunOnApp: func(context.Context, string, map[string]any) (map[string]any, error) {
			return map[string]any{"app": "Clock", "picture": map[string]any{"type": "image/jpeg", "data": "/9j/"}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return phone
}

// looker calls screen, then answers once it has the result. last is the
// contents of its latest request.
type looker struct {
	calls int
	last  []*genai.Content
}

func (l *looker) Name() string { return "looker" }

func (l *looker) Capabilities() model.Capabilities { return model.Capabilities{} }

func (l *looker) GenerateContent(_ context.Context, req *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	l.calls++
	l.last = slices.Clone(req.Contents)
	answer := &genai.Content{Role: genai.RoleModel, Parts: []*genai.Part{
		{FunctionCall: &genai.FunctionCall{ID: "look", Name: "screen", Args: map[string]any{}}},
	}}
	if l.calls > 1 {
		answer = genai.NewContentFromText("A clock.", genai.RoleModel)
	}
	return func(yield func(*model.LLMResponse, error) bool) {
		yield(&model.LLMResponse{Content: answer, TurnComplete: true}, nil)
	}
}

// The phone's app answers screen with a picture, and the model gets it as an
// image after the tool's result.
func TestModelSeesToolPictures(t *testing.T) {
	jpeg := []byte{0xff, 0xd8, 0xff}
	c := testConfig()
	c.Tools = phoneTools(t)
	llm := &looker{}
	a, err := newAgent(c, llm, nil, 100000, persona)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := answer(t, a, Message{ID: "m1", Text: "what's on the screen?"}); err != nil {
		t.Fatal(err)
	}

	parts := llm.last[len(llm.last)-1].Parts
	if len(parts) != 2 || parts[0].FunctionResponse == nil {
		t.Fatalf("the model got %+v after the tool ran", parts)
	}
	if image := parts[1].InlineData; image == nil || image.MIMEType != "image/jpeg" || !bytes.Equal(image.Data, jpeg) {
		t.Errorf("the model got %+v, not the picture", parts[1])
	}
}
