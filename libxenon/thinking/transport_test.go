package thinking

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A reply that sends its headers, then nothing, ends with errStalled rather
// than waiting for ever.
func TestStalledReply(t *testing.T) {
	replySilence = 100 * time.Millisecond
	silent := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("data: hello\n\n"))
		w.(http.Flusher).Flush()
		select {
		case <-silent:
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(silent)

	resp, err := (&http.Client{Transport: bounded(Config{WaitSeconds: 5})}).Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.ReadAll(resp.Body); err != errStalled {
		t.Errorf("the silent reply ended with %v", err)
	}
}
