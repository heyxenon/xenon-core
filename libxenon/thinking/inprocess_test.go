package thinking

import (
	"io"
	"net/http"
	"testing"
)

// A request through inProcess reaches the handler in this process, and the
// answer streams back with the handler's status and headers.
func TestInProcess(t *testing.T) {
	client := &http.Client{Transport: inProcess(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, "data: one\n")
		w.(http.Flusher).Flush()
		io.WriteString(w, "data: "+r.URL.Path+"\n")
	})}
	resp, err := client.Get("http://local/v1/chat/completions")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusAccepted || resp.Header.Get("Content-Type") != "text/event-stream" || string(body) != "data: one\ndata: /v1/chat/completions\n" {
		t.Errorf("got %d %v %q", resp.StatusCode, resp.Header, body)
	}
}
