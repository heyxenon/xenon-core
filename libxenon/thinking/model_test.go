package thinking

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"charm.land/catwalk/v3/pkg/catwalk"
	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

// sentToClaude is what a request to Claude asked, as the tests check it.
type sentToClaude struct {
	Stream   bool
	Thinking struct {
		Type, Display string
		BlockBinding  struct {
			PrefixMismatchBehavior string `json:"prefix_mismatch_behavior"`
		} `json:"block_binding"`
	}
	Messages []struct {
		Content []struct{ Type, Signature string }
	}
	beta string
}

// askClaude sends history to a fake Claude as the model with id, the way
// compaction's summary asks when config is nil, and returns the reply and
// what was sent.
func askClaude(t *testing.T, id string, config *genai.GenerateContentConfig, history []*genai.Content) (string, sentToClaude) {
	var sent sentToClaude
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &sent)
		sent.beta = strings.Join(r.Header.Values("anthropic-beta"), ",")
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range []string{
			`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"` + id + `","content":[],"stop_reason":null,"usage":{"input_tokens":1,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Summary."}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
			`{"type":"message_stop"}`,
		} {
			var typ struct{ Type string }
			_ = json.Unmarshal([]byte(e), &typ)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", typ.Type, e)
		}
	}))
	defer server.Close()

	c := testConfig()
	c.Model = Model{Provider: string(catwalk.InferenceProviderAnthropic), Key: "key"}
	p := catwalk.Provider{ID: catwalk.InferenceProviderAnthropic, APIEndpoint: server.URL, Type: catwalk.TypeMessages}
	m := catwalk.Model{ID: id, DefaultMaxTokens: 128000, Reasoning: catwalk.Reasoning{Thinking: catwalk.ThinkingAlways}}
	llm, _, err := modelFor(c, p, m)
	if err != nil {
		t.Fatal(err)
	}
	var reply string
	for resp, err := range llm.GenerateContent(t.Context(), &model.LLMRequest{Model: id, Contents: history, Config: config}, false) {
		if err != nil {
			t.Fatal(err)
		}
		reply = resp.Content.Parts[0].Text
	}
	return reply, sent
}

// changedHistory is the shape of a chat that broke: a thought whose history
// compaction or a dropped tool call has since changed.
var changedHistory = []*genai.Content{
	genai.NewContentFromText("Open Paint", genai.RoleUser),
	{Role: genai.RoleModel, Parts: []*genai.Part{
		{Thought: true, Text: "First the devices.", ThoughtSignature: []byte("sig-1")},
		{FunctionCall: &genai.FunctionCall{ID: "toolu_1", Name: "devices"}},
	}},
	{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{ID: "toolu_1", Name: "devices", Response: map[string]any{"output": "pc"}}}}},
}

// TestClaudeSummaryOfChangedHistory checks compaction's summary call: asked
// for a whole reply at a large max_tokens, it must stream, keep the thought's
// signature as it was, and ask Claude to drop a thought that no longer
// matches rather than refuse.
func TestClaudeSummaryOfChangedHistory(t *testing.T) {
	reply, sent := askClaude(t, "claude-opus-5-5", nil, changedHistory)
	if reply != "Summary." || !sent.Stream {
		t.Errorf("reply %q, streamed %v; want the whole reply, streamed", reply, sent.Stream)
	}
	if sent.Thinking.Type != "adaptive" || sent.Thinking.BlockBinding.PrefixMismatchBehavior != "drop_block" || !strings.Contains(sent.beta, "thinking-binding-controls-2026-08-01") {
		t.Errorf("thinking %+v, beta %q; want adaptive with drop_block", sent.Thinking, sent.beta)
	}
	if got := sent.Messages[1].Content[0]; got.Type != "thinking" || got.Signature != "sig-1" {
		t.Errorf("thought sent as %+v; want it with its signature unchanged", got)
	}
}

// TestClaudeKeepsItsThinking checks that a turn's own thinking setting stays
// as it was, with only drop_block added.
func TestClaudeKeepsItsThinking(t *testing.T) {
	asked := &genai.GenerateContentConfig{ThinkingConfig: &genai.ThinkingConfig{ThinkingBudget: genai.Ptr[int32](-1)}}
	_, sent := askClaude(t, "claude-opus-5-5", asked, changedHistory)
	if sent.Thinking.Type != "adaptive" || sent.Thinking.Display != "summarized" || sent.Thinking.BlockBinding.PrefixMismatchBehavior != "drop_block" {
		t.Errorf("thinking %+v; want adaptive, summarized, with drop_block", sent.Thinking)
	}
}

// TestOlderClaudeUnchanged checks that a model that doesn't check a
// thought's history gets no setting it would refuse.
func TestOlderClaudeUnchanged(t *testing.T) {
	_, sent := askClaude(t, "claude-haiku-4-5", nil, changedHistory)
	if sent.Thinking.Type != "" || strings.Contains(sent.beta, "thinking-binding") {
		t.Errorf("thinking %+v, beta %q; want neither", sent.Thinking, sent.beta)
	}
}
