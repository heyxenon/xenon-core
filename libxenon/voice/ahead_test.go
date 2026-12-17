package voice

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// request is what the stand-in agent's turn would send for text.
func request(_ context.Context, chat, text string) ([]byte, error) {
	said, err := json.Marshal(text)
	return []byte(`{"model":"m","stream":true,"max_tokens":1024,"messages":[{"role":"user","content":` + string(said) + `}]}`), err // keys out of order, as the turn's are
}

// llama is a stand-in llama-server with drafts: it keeps each request in
// order, as "read: <prompt>", "draft: <body>".
type llama struct {
	mu  sync.Mutex
	got []string
}

func (l *llama) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	l.mu.Lock()
	defer l.mu.Unlock()
	switch r.URL.Path {
	case "/props":
		_, _ = io.WriteString(w, `{"draft":{"prefill_tps":900,"decode_tps":60}}`)
	case "/apply-template":
		var req struct{ Messages []struct{ Content string } }
		_ = json.Unmarshal(body, &req)
		prompt, _ := json.Marshal(map[string]string{"prompt": "<user>" + req.Messages[0].Content + "<end><assistant>"})
		_, _ = w.Write(prompt)
	case "/completion":
		var req struct{ Prompt string }
		_ = json.Unmarshal(body, &req)
		l.got = append(l.got, "read: "+req.Prompt)
		_, _ = io.WriteString(w, `{}`)
	case "/v1/chat/completions":
		l.got = append(l.got, "draft: "+string(body))
		_, _ = io.WriteString(w, "data: {}\n\n")
	}
}

func (l *llama) requests() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.got...)
}

// With a model on this device, each finished line is read ahead, a pause is
// drafted after the last read, and the turn is asked after the draft, with
// the draft being the turn's own request plus its four fields.
func TestTalkReadsAheadThenDrafts(t *testing.T) {
	l := &llama{}
	server := httptest.NewServer(l)
	defer server.Close()
	a := &app{}
	ahead := NewAhead(t.Context(), to(server), request, waits)
	if !ahead.drafts {
		t.Fatal("a llama-server whose /props has draft takes drafts")
	}
	talk := newTalk(a)
	talk.Ahead = func() *Ahead { return ahead }
	talk.Set("c1", true)
	talk.Heard(Heard{Words: "what's the weather", Done: true})
	waitFor(t, "the first line read", func() bool { return len(l.requests()) >= 1 })
	talk.Heard(Heard{Words: "in Paris", Done: true})
	waitFor(t, "the ask", func() bool { return len(a.asks()) > 0 })
	got := l.requests()
	want := []string{"read: <user>what's the weather", "read: <user>what's the weather in Paris"}
	if len(got) < 3 || got[0] != want[0] || got[len(got)-2] != want[1] || !strings.HasPrefix(got[len(got)-1], "draft: ") {
		t.Fatalf("llama-server got %q", got)
	}
	sent := strings.TrimPrefix(got[len(got)-1], "draft: ")
	body, _ := request(t.Context(), "c1", "what's the weather in Paris")
	if !strings.HasPrefix(sent, strings.TrimSuffix(string(body), "}")) {
		t.Fatalf("the draft\n%s\nisn't the turn's request in its order\n%s", sent, body)
	}
	var draft, real map[string]any
	_ = json.Unmarshal([]byte(sent), &draft)
	_ = json.Unmarshal(body, &real)
	for field, value := range map[string]any{"draft": true, "deadline_ms": 1000.0, "admit_tokens": 8.0, "slice_ms": 100.0} {
		if draft[field] != value {
			t.Errorf("the draft's %s is %v, want %v", field, draft[field], value)
		}
		delete(draft, field)
	}
	if d, r := mustJSON(draft), mustJSON(real); d != r {
		t.Fatalf("the draft without its fields is\n%s\nthe turn's request\n%s", d, r)
	}
	if a.asks()[0] != "c1: what's the weather in Paris" {
		t.Fatalf("asked %q", a.asks())
	}
	talk.Heard(Heard{Words: "and Rome", Done: true})
	waitFor(t, "a read after the draft", func() bool { return len(l.requests()) > len(got) })
	if after := l.requests()[len(got)]; after != "read: <user>and Rome" {
		t.Fatalf("after the draft llama-server got %q, want the newer words read", after)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
