package lend

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// A borrowed call waits for the one before it, but not for ever.
func TestEnterWaitsItsTurn(t *testing.T) {
	gate := make(chan struct{}, 1)
	if !enter(context.Background(), gate, time.Second) {
		t.Fatal("an empty gate refused a call")
	}
	if enter(context.Background(), gate, 10*time.Millisecond) {
		t.Fatal("a full gate let a second call in")
	}
	go func() { time.Sleep(10 * time.Millisecond); <-gate }()
	if !enter(context.Background(), gate, time.Second) {
		t.Fatal("a call waiting its turn was refused once the gate freed up")
	}
}

// The lender passes chats to its llama-server and refuses with a status the
// borrower knows, one borrowed call at a time.
func TestLenderServesOnlyItsModel(t *testing.T) {
	release := make(chan struct{})
	llama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the borrower's key reached llama-server")
		}
		if r.URL.Path == "/v1/chat/completions" && r.URL.Query().Get("hold") != "" {
			<-release
		}
		_, _ = io.WriteString(w, r.URL.Path)
	}))
	defer llama.Close()
	toLlama := &http.Client{Transport: rewriteTo(llama.URL)}
	var lent error
	busy := make(chan bool, 4)
	l := NewLender(func() (*http.Client, error) { return toLlama, lent }, func(b bool) { busy <- b })
	routes := http.NewServeMux()
	l.Routes(routes)
	lender := httptest.NewServer(routes)
	defer lender.Close()

	if got := call(t, lender.URL+"/model/v1/models"); got != "200 /v1/models" {
		t.Fatalf("the model list came back %q", got)
	}
	if got := call(t, lender.URL+"/model/slots/0"); !strings.HasPrefix(got, "404") {
		t.Fatalf("llama-server's other routes answered %q, want 404", got)
	}
	lent = ErrStopped
	if got := call(t, lender.URL+"/model/v1/models"); !strings.HasPrefix(got, "503") {
		t.Fatalf("a stopped model answered %q, want 503", got)
	}
	lent = ErrNotLending
	if got := call(t, lender.URL+"/model/v1/models"); !strings.HasPrefix(got, "403") {
		t.Fatalf("a device that doesn't lend answered %q, want 403", got)
	}
	lent = nil
	go call(t, lender.URL+"/model/v1/chat/completions?hold=1")
	if !<-busy {
		t.Fatal("the lender didn't say it is busy")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, lender.URL+"/model/v1/chat/completions", nil)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
		t.Fatalf("a second borrowed call got %d while the first ran", resp.StatusCode)
	}
	close(release)
}

// A borrowed call fails with the word for how the lender failed, and a
// model's own answer passes through.
func TestBorrowedSaysWhyInWords(t *testing.T) {
	status, cut, reply := http.StatusOK, false, "data: {}\n\n"
	lender := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/model/v1/chat/completions" {
			t.Errorf("the call went to %s", r.URL.Path)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
		if cut {
			w.(http.Flusher).Flush()
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
		}
	}))
	defer lender.Close()
	online, lentState := true, "ready"
	stateWait = time.Millisecond
	client := &http.Client{Transport: borrowed{func() (peer, error) {
		return peer{label: "My laptop", online: online, lent: network.Lent{Model: "m", State: lentState}, url: lender.URL + "/model", next: http.DefaultTransport}, nil
	}}}
	ask := func() error {
		resp, err := client.Post("http://llama/v1/chat/completions", "application/json", strings.NewReader("{}"))
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		_, err = io.ReadAll(resp.Body)
		return err
	}
	for _, c := range []struct {
		status int
		cut    bool
		online bool
		lent   string
		want   string
	}{
		{http.StatusOK, false, true, "ready", ""},
		{http.StatusBadRequest, false, true, "ready", ""}, // the model's own refusal, for the model client to read
		{http.StatusTooManyRequests, false, true, "ready", "model.busy_on"},
		{http.StatusServiceUnavailable, false, true, "ready", "model.stopped_on"},
		{http.StatusForbidden, false, true, "ready", "model.not_lent"},
		{http.StatusOK, true, true, "ready", "chat.away"},
		{http.StatusOK, true, true, "stopped", "model.stopped_on"}, // its model stopped mid-reply
		{http.StatusOK, false, false, "ready", "chat.offline"},
	} {
		status, cut, online, lentState = c.status, c.cut, c.online, c.lent
		err := ask()
		var word *words.Word
		switch {
		case c.want == "" && err != nil:
			t.Errorf("status %d failed with %v", c.status, err)
		case c.want != "" && (!errors.As(err, &word) || word.Key != c.want || word.Args["device"] != "My laptop"):
			t.Errorf("status %d, cut %v, online %v failed with %v, want %s about My laptop", c.status, c.cut, c.online, err, c.want)
		}
	}
	// The lender's network refuses with a word of its own, not "doesn't lend".
	status, online, lentState, reply = http.StatusForbidden, true, "ready", `{"word":"control.caller_beside"}`+"\n"
	var word *words.Word
	if err := ask(); !errors.As(err, &word) || word.Key != "control.caller_beside" {
		t.Errorf("the network's refusal failed with %v, want control.caller_beside", err)
	}
	if Asking() {
		t.Error("a borrowed call still counts as answering after its reply closed")
	}
}

func TestDeviceOf(t *testing.T) {
	if device, ok := DeviceOf(Provider("laptop")); !ok || device != "laptop" {
		t.Fatalf("got %q, %v", device, ok)
	}
	if _, ok := DeviceOf("endpoint:ollama"); ok {
		t.Fatal("an endpoint was taken for a device")
	}
}

// rewriteTo sends every request to base, as llama-server's socket client would.
type rewriteTo string

func (base rewriteTo) RoundTrip(r *http.Request) (*http.Response, error) {
	out := r.Clone(r.Context())
	out.URL.Scheme, out.URL.Host = "http", strings.TrimPrefix(string(base), "http://")
	return http.DefaultTransport.RoundTrip(out)
}

func call(t *testing.T, url string) string {
	method := http.MethodGet
	if strings.Contains(url, "chat/completions") {
		method = http.MethodPost
	}
	req, _ := http.NewRequest(method, url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Error(err)
		return ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return strings.Fields(resp.Status)[0] + " " + strings.TrimSpace(string(body))
}
