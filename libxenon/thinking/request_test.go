package thinking

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Request is the body the next turn sends, made without sending it or
// storing anything, the same each time.
func TestRequestIsTheRealRequest(t *testing.T) {
	bodies := make(chan []byte, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies <- body
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"id":"1","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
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
	if _, err := answer(t, a, Message{ID: "m1", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	<-bodies
	start := time.Now()
	first, err := a.Request(t.Context(), "c1", "and the kitchen")
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 300*time.Millisecond {
		t.Fatalf("Request took %v: the model client retried the request it kept", took)
	}
	second, err := a.Request(t.Context(), "c1", "and the kitchen")
	if err != nil {
		t.Fatal(err)
	}
	if len(bodies) > 0 {
		t.Fatal("Request reached the model")
	}
	if string(first) != string(second) {
		t.Fatalf("two Requests differ:\n%s\n%s", first, second)
	}
	if _, err := answer(t, a, Message{ID: "m2", Text: "and the kitchen"}); err != nil {
		t.Fatal(err)
	}
	if real := <-bodies; string(real) != string(first) {
		t.Fatalf("the turn sent\n%s\nRequest made\n%s", real, first)
	}
}
