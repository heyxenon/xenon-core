package voice

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// to is a client that reaches server whatever the host, as llama-server's
// socket client does.
func to(server *httptest.Server) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", server.Listener.Addr().String())
	}}}
}

// Say hands over the natural voice's sound in whole samples, however the
// stream cuts it, and a hush stops it mid-stream.
func TestSayStreamsWholeSamples(t *testing.T) {
	endless := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var asked struct {
			Input  string
			Format string `json:"response_format"`
			Stream bool
		}
		_ = json.NewDecoder(r.Body).Decode(&asked)
		if r.URL.Path != "/tts" || !asked.Stream || asked.Format != "pcm" {
			http.Error(w, "not a streamed pcm /tts", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "audio/pcm;rate=24000;encoding=float;bits=32")
		for _, n := range []int{7, 13, 4, 1, 3} { // 28 bytes: 7 samples
			_, _ = w.Write(make([]byte, n))
			w.(http.Flusher).Flush()
		}
		if asked.Input == "and on" {
			<-endless
		}
	}))
	defer server.Close()
	defer close(endless)
	var pieces, total int
	err := Say(t.Context(), to(server), "Hello there.", func(pcm []byte) {
		if len(pcm)%4 != 0 {
			t.Errorf("a piece of %d bytes", len(pcm))
		}
		pieces, total = pieces+1, total+len(pcm)
	})
	if err != nil || total != 28 {
		t.Fatalf("Say got %d bytes in %d pieces, %v; want 28", total, pieces, err)
	}

	ctx, hush := context.WithCancel(t.Context())
	done := make(chan error)
	go func() { done <- Say(ctx, to(server), "and on", func([]byte) { hush() }) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("a hushed Say ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a hush didn't stop Say")
	}
}
