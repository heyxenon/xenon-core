package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Ahead is the model on this device, which talk reads the person's words
// into while they talk, so the answer starts sooner: each finished line is
// read into llama-server's cache, and at a pause the reply is drafted.
type Ahead struct {
	client  *http.Client // reaches llama-server
	request func(ctx context.Context, chat, text string) ([]byte, error)
	config  Config
	drafts  bool // llama-server takes drafts: GET /props has "draft" (speculative-draft.patch)
}

// NewAhead is the model client reaches, whose turns send what request
// builds; it drafts if llama-server says it takes drafts.
func NewAhead(ctx context.Context, client *http.Client, request func(ctx context.Context, chat, text string) ([]byte, error), c Config) *Ahead {
	a := &Ahead{client: client, request: request, config: c}
	var props struct{ Draft json.RawMessage }
	if resp, err := a.call(ctx, http.MethodGet, "/props", nil); err == nil {
		a.drafts = json.NewDecoder(resp.Body).Decode(&props) == nil && props.Draft != nil
		resp.Body.Close()
	}
	return a
}

// Read has llama-server read the turn that asks text in chat, up to the end
// of text, without writing a reply.
func (a *Ahead) Read(ctx context.Context, chat, text string) error {
	body, err := a.request(ctx, chat, text)
	if err != nil {
		return err
	}
	var templated struct{ Prompt string }
	if err := a.post(ctx, "/apply-template", body, &templated); err != nil {
		return err
	}
	prompt := templated.Prompt
	if end := strings.LastIndex(prompt, text); end >= 0 {
		prompt = prompt[:end+len(text)]
	}
	read, _ := json.Marshal(map[string]any{"prompt": prompt, "n_predict": 0, "cache_prompt": true})
	return a.post(ctx, "/completion", read, nil)
}

// Draft has llama-server write the reply to the turn that asks text in chat
// ahead, if it takes drafts. It leaves once the reply starts; llama-server
// writes the rest for the turn to be answered from. llama-server refuses it,
// with 503, when it couldn't start the reply before the turn is asked.
func (a *Ahead) Draft(ctx context.Context, chat, text string) error {
	if !a.drafts {
		return nil
	}
	body, err := a.request(ctx, chat, text)
	if err != nil {
		return err
	}
	// The turn's body as it is, the draft's fields added at its end:
	// llama-server answers from a draft only a request equal to it, its keys
	// in the same order.
	c := a.config
	draft := bytes.TrimSuffix(bytes.TrimSpace(body), []byte("}"))
	draft = fmt.Appendf(draft, `,"draft":true,"deadline_ms":%d,"admit_tokens":%d,"slice_ms":%d}`,
		seconds(c.TurnOverSeconds).Milliseconds(), c.DraftStartTokens, seconds(c.DraftSliceSeconds).Milliseconds())
	resp, err := a.call(ctx, http.MethodPost, "/v1/chat/completions", draft)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	_, err = resp.Body.Read(make([]byte, 1))
	return err
}

// post posts body to path and reads the answer into v, unless v is nil.
func (a *Ahead) post(ctx context.Context, path string, body []byte, v any) error {
	resp, err := a.call(ctx, http.MethodPost, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	if v == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

func (a *Ahead) call(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://llama"+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	return a.client.Do(req)
}
