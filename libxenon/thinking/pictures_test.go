package thinking

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
// image after the tool's result, in that request and in the next turn's.
func TestModelSeesToolPictures(t *testing.T) {
	jpeg := []byte{0xff, 0xd8, 0xff}
	c := testConfig()
	c.Tools, c.Pictures = phoneTools(t), t.TempDir()
	llm := &looker{}
	a, err := newAgent(c, llm, nil, 100000, persona)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []Message{{ID: "m1", Text: "what's on the screen?"}, {ID: "m2", Text: "and now?"}} {
		if _, err := answer(t, a, m); err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(llm.last, func(c *genai.Content) bool { return c.Parts[0].FunctionResponse != nil })
		if i < 0 {
			t.Fatalf("the model got no tool result after %q", m.Text)
		}
		parts := llm.last[i].Parts
		if len(parts) != 2 {
			t.Fatalf("the model got %+v after the tool ran", parts)
		}
		if image := parts[1].InlineData; image == nil || image.MIMEType != "image/jpeg" || !bytes.Equal(image.Data, jpeg) {
			t.Errorf("the model got %+v, not the picture", parts[1])
		}
	}
}

// Of many pictures, a request shows the newest, and the oldest drop out in
// steps.
func TestPicturesShownDropOutInSteps(t *testing.T) {
	dir := t.TempDir()
	p := pictures{dir}
	var contents []*genai.Content
	var shown []int
	for i := range 12 {
		data := []byte{byte(i)}
		sum := sha256.Sum256(data)
		hash := hex.EncodeToString(sum[:])
		if err := KeepPicture(dir, hash, data); err != nil {
			t.Fatal(err)
		}
		output := "{}\n[picture " + hash + " image/jpeg]"
		contents = append(contents, &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{Response: map[string]any{"output": output}}}}})
		req := &model.LLMRequest{Contents: slices.Clone(contents)}
		p.show(nil, req)
		n := 0
		for _, c := range req.Contents {
			n += len(c.Parts) - 1
		}
		shown = append(shown, n)
	}
	if want := []int{1, 2, 3, 4, 5, 6, 2, 3, 4, 5, 6, 2}; !slices.Equal(shown, want) {
		t.Errorf("shown %v pictures, want %v", shown, want)
	}
}
