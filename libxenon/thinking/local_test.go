package thinking

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

// A model on this device has its reply capped to a quarter of its window,
// and a turn whose llama-server goes away halfway ends saying so.
func TestLocalCapsTheReplyAndSaysWhenGone(t *testing.T) {
	asked := make(chan int, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Max int `json:"max_completion_tokens"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		asked <- req.Max
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"id":"1","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"h"}}]}`+"\n\n")
		if len(asked) == 1 { // the first question gets its answer
			_, _ = io.WriteString(w, `data: {"id":"1","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"content":"i"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		w.(http.Flusher).Flush()
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	}))
	defer server.Close()
	toServer := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", server.Listener.Addr().String())
	}}}
	c := testConfig()
	c.Model = Model{Provider: "local", Name: "stand-in"}
	a, err := localAgent(c, toServer, 2048)
	if err != nil {
		t.Fatal(err)
	}
	if reply, err := answer(t, a, Message{ID: "m1", Text: "hi"}); err != nil || reply != "hi" {
		t.Fatalf("got %q, %v; want %q", reply, err, "hi")
	}
	_, err = answer(t, a, Message{ID: "m2", Text: "again"})
	var said *words.Word
	if !errors.As(err, &said) || said.Key != "chat.model_gone" {
		t.Fatalf("a dropped turn ended with %v, want chat.model_gone", err)
	}
	if first, second := <-asked, <-asked; first != 512 || second != 512 {
		t.Fatalf("the model was asked for replies of %d and %d tokens, want 512", first, second)
	}
}

// A borrowed model's turn ends with the word its client gave, at once.
func TestBorrowedSaysTheClientsWord(t *testing.T) {
	busy := &words.Word{Key: "model.busy_on", Args: words.Args{"device": "My laptop"}}
	calls := 0
	client := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, busy
	})}
	c := testConfig()
	c.Model = Model{Provider: "device:laptop", Name: "stand-in"}
	a, err := Borrowed(c, client, 8192)
	if err != nil {
		t.Fatal(err)
	}
	_, err = answer(t, a, Message{ID: "m1", Text: "hi"})
	var said *words.Word
	if !errors.As(err, &said) || said.Key != busy.Key || calls != 1 {
		t.Fatalf("the turn ended with %v after %d calls, want %s after 1", err, calls, busy.Key)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
