package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func lookup(_ context.Context, host string) ([]string, error) {
	return map[string][]string{"heyxenon.store": {"23.164.52.36"}}[host], nil
}

func TestTheRelayConnectsOnlyToTheNetworksServers(t *testing.T) {
	a, err := newAllowed("https://heyxenon.store", lookup)
	if err != nil {
		t.Fatal(err)
	}
	for target, want := range map[string]bool{
		"heyxenon.store:443": true,
		"23.164.52.36:443":   true, // an address of its name
		"heyxenon.store:22":  false,
		"23.164.52.36:22":    false,
		"example.com:443":    false,
		"9.9.9.9:443":        false,
		"127.0.0.1:8080":     false,
		"heyxenon.store":     false,
	} {
		if got := a.check(t.Context(), target); got != want {
			t.Errorf("check(%q) = %v, want %v", target, got, want)
		}
	}
}

// relay is a relay whose only server, "heyxenon.store:443", is serve, over
// a pipe; dialed counts the connections it made.
type relay struct {
	*httptest.Server
	s      *server
	mu     sync.Mutex
	dialed int
}

func newRelay(t *testing.T, serve func(conn net.Conn)) *relay {
	a, err := newAllowed("https://heyxenon.store", lookup)
	if err != nil {
		t.Fatal(err)
	}
	r := &relay{}
	r.s = newServer(a, func(_ context.Context, _, _ string) (net.Conn, error) {
		r.mu.Lock()
		r.dialed++
		r.mu.Unlock()
		relayEnd, serverEnd := net.Pipe()
		go serve(serverEnd)
		return relayEnd, nil
	})
	routes := http.NewServeMux()
	r.s.Routes(routes)
	r.Server = httptest.NewServer(routes)
	t.Cleanup(r.Close)
	return r
}

func echo(conn net.Conn) {
	_, _ = io.Copy(conn, conn)
}

func (r *relay) call(t *testing.T, method, path, from string, body []byte) (int, string) {
	t.Helper()
	request, _ := http.NewRequest(method, r.URL+path, bytes.NewReader(body))
	if from != "" {
		request.Header.Set("X-Forwarded-For", from)
	}
	response, err := r.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	answer, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(answer)
}

func (r *relay) open(t *testing.T, from string) string {
	t.Helper()
	status, answer := r.call(t, "POST", "/relay/streams", from, []byte(`{"target":"heyxenon.store:443"}`))
	if status != http.StatusOK {
		t.Fatalf("opening: %d %s", status, answer)
	}
	return answer[strings.Index(answer, `"id":"`)+6 : strings.Index(answer, `","remote"`)]
}

// helloFor is the TLS hello a device sends first to reach name.
func helloFor(t *testing.T, name string) []byte {
	t.Helper()
	device, server := net.Pipe()
	defer server.Close()
	go func() { _ = tls.Client(device, &tls.Config{ServerName: name, InsecureSkipVerify: true}).Handshake() }()
	hello := make([]byte, 1<<16)
	n, err := server.Read(hello)
	if err != nil {
		t.Fatal(err)
	}
	return hello[:n]
}

// greeted is a stream to the server whose TLS hello the relay passed on.
func (r *relay) greeted(t *testing.T) string {
	t.Helper()
	id := r.open(t, "")
	hello := helloFor(t, "heyxenon.store")
	if status, _ := r.call(t, "POST", "/relay/streams/"+id, "", hello); status != http.StatusNoContent {
		t.Fatalf("sending the hello: %d", status)
	}
	if _, polled := r.call(t, "GET", "/relay/streams/"+id+"?wait=5", "", nil); polled != string(hello) {
		t.Fatalf("the server got %d bytes, want the %d of the hello", len(polled), len(hello))
	}
	return id
}

func TestAStreamCarriesBytesBothWays(t *testing.T) {
	r := newRelay(t, echo)
	id := r.greeted(t)
	if status, _ := r.call(t, "POST", "/relay/streams/"+id, "", []byte("hello")); status != http.StatusNoContent {
		t.Fatalf("sending: %d", status)
	}
	if status, polled := r.call(t, "GET", "/relay/streams/"+id+"?wait=5", "", nil); status != http.StatusOK || polled != "hello" {
		t.Fatalf("polled %d %q, want hello", status, polled)
	}
	if status, _ := r.call(t, "DELETE", "/relay/streams/"+id, "", nil); status != http.StatusNoContent {
		t.Fatalf("closing: %d", status)
	}
	if status, _ := r.call(t, "GET", "/relay/streams/"+id, "", nil); status != http.StatusNotFound {
		t.Fatalf("polling a closed stream: %d, want 404", status)
	}
}

func TestAStreamEndsOnceTheServerIsDoneAndAllWasPolled(t *testing.T) {
	r := newRelay(t, func(conn net.Conn) {
		_, _ = conn.Write([]byte("bye"))
		conn.Close()
	})
	id := r.open(t, "")
	if _, polled := r.call(t, "GET", "/relay/streams/"+id+"?wait=5", "", nil); polled != "bye" {
		t.Fatalf("polled %q, want bye", polled)
	}
	if status, _ := r.call(t, "GET", "/relay/streams/"+id+"?wait=5", "", nil); status != http.StatusGone {
		t.Fatalf("polled %d after the server closed, want 410", status)
	}
}

func TestAPollWithNothingSentAnswersEmpty(t *testing.T) {
	r := newRelay(t, echo)
	id := r.open(t, "")
	if status, polled := r.call(t, "GET", "/relay/streams/"+id+"?wait=0", "", nil); status != http.StatusOK || polled != "" {
		t.Fatalf("polled %d %q, want 200 and nothing", status, polled)
	}
}

func TestTheRelayOpensNoStreamToAnotherServer(t *testing.T) {
	r := newRelay(t, echo)
	for _, body := range []string{`{"target":"example.com:443"}`, `{"target":"heyxenon.store:22"}`, `{}`, `not JSON`} {
		if status, _ := r.call(t, "POST", "/relay/streams", "", []byte(body)); status != http.StatusForbidden && status != http.StatusBadRequest {
			t.Errorf("opening %s: %d, want it refused", body, status)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.dialed != 0 {
		t.Errorf("dialed %d times, want none", r.dialed)
	}
}

func TestAStreamCarriesOnlyTLSToTheAllowedName(t *testing.T) {
	r := newRelay(t, echo)
	for name, hello := range map[string][]byte{
		"another site": helloFor(t, "q-docs.fablnx.com"),
		"no name":      helloFor(t, ""),
		"plain bytes":  []byte("GET /server-status HTTP/1.1\r\n\r\n"),
	} {
		id := r.open(t, "")
		if status, _ := r.call(t, "POST", "/relay/streams/"+id, "", hello); status != http.StatusForbidden {
			t.Errorf("sending %s: %d, want 403", name, status)
		}
		if status, _ := r.call(t, "GET", "/relay/streams/"+id+"?wait=0", "", nil); status != http.StatusNotFound {
			t.Errorf("polling after %s: %d, want the stream closed", name, status)
		}
	}
}

func TestAHelloSentInPiecesIsCarriedWhole(t *testing.T) {
	r := newRelay(t, echo)
	id := r.open(t, "")
	hello := helloFor(t, "heyxenon.store")
	for _, piece := range [][]byte{hello[:3], hello[3:100], hello[100:]} {
		if status, _ := r.call(t, "POST", "/relay/streams/"+id, "", piece); status != http.StatusNoContent {
			t.Fatalf("sending a piece: %d", status)
		}
	}
	if _, polled := r.call(t, "GET", "/relay/streams/"+id+"?wait=5", "", nil); polled != string(hello) {
		t.Fatalf("the server got %d bytes, want the %d of the hello", len(polled), len(hello))
	}
}

func TestEachAddressOpensSoManyStreamsAtOnce(t *testing.T) {
	r := newRelay(t, echo)
	for range mostStreamsEach {
		r.open(t, "203.0.113.1")
	}
	if status, _ := r.call(t, "POST", "/relay/streams", "203.0.113.1", []byte(`{"target":"heyxenon.store:443"}`)); status != http.StatusTooManyRequests {
		t.Fatalf("opening one more: %d, want 429", status)
	}
	r.open(t, "203.0.113.2") // another address still can
}

func TestASendIsCapped(t *testing.T) {
	r := newRelay(t, echo)
	id := r.open(t, "")
	if status, _ := r.call(t, "POST", "/relay/streams/"+id, "", make([]byte, mostSent+1)); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("sending too much: %d, want 413", status)
	}
}

func TestAStreamNoOneUsesCloses(t *testing.T) {
	r := newRelay(t, echo)
	r.s.idle = time.Millisecond
	id := r.open(t, "")
	time.Sleep(5 * time.Millisecond)
	r.s.dropIdle()
	if status, _ := r.call(t, "GET", "/relay/streams/"+id, "", nil); status != http.StatusNotFound {
		t.Fatalf("polling an idle stream: %d, want 404", status)
	}
}

func TestAStreamIsPolledOnceAtATime(t *testing.T) {
	r := newRelay(t, echo)
	id := r.open(t, "")
	waiting := make(chan int)
	go func() {
		status, _ := r.call(t, "GET", "/relay/streams/"+id+"?wait=2", "", nil)
		waiting <- status
	}()
	time.Sleep(200 * time.Millisecond)
	if status, _ := r.call(t, "GET", "/relay/streams/"+id+"?wait=0", "", nil); status != http.StatusConflict {
		t.Fatalf("a second poll: %d, want 409", status)
	}
	<-waiting
}
