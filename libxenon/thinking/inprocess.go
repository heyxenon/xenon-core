package thinking

import (
	"fmt"
	"io"
	"net/http"
	"sync"
)

// inProcess is a transport that answers each request with serve, in this
// process, streaming the response as serve writes it.
type inProcess http.HandlerFunc

func (serve inProcess) RoundTrip(r *http.Request) (*http.Response, error) {
	body, write := io.Pipe()
	w := &streamed{header: http.Header{}, body: write, started: make(chan struct{})}
	go func() {
		serve(w, r)
		w.WriteHeader(http.StatusOK) // in case serve wrote nothing
		write.Close()
	}()
	<-w.started
	return &http.Response{Status: fmt.Sprintf("%d %s", w.status, http.StatusText(w.status)), StatusCode: w.status, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: w.header, Body: body, ContentLength: -1, Request: r}, nil
}

// streamed is the response serve writes for inProcess: its header and
// status once it starts, then its body through a pipe.
type streamed struct {
	header  http.Header
	status  int
	body    *io.PipeWriter
	started chan struct{} // closed once the status is set
	once    sync.Once
}

func (s *streamed) Header() http.Header { return s.header }

func (s *streamed) WriteHeader(status int) {
	s.once.Do(func() {
		s.status = status
		close(s.started)
	})
}

func (s *streamed) Write(b []byte) (int, error) {
	s.WriteHeader(http.StatusOK)
	return s.body.Write(b)
}

// Flush does nothing: each write reaches the reader as it is made.
func (s *streamed) Flush() {}
