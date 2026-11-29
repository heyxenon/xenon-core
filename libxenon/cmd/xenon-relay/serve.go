package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"tailscale.com/util/limiter"
)

const (
	mostStreams     = 512              // open at once, from everyone; each holds up to a megabyte not yet polled
	mostStreamsEach = 8                // open at once, from one address
	mostOpenBody    = 1024             // a request to open a stream
	idleFor         = time.Minute      // a stream no one polls or sends to for this long closes
	longestWait     = 25 * time.Second // a poll waits this long at most for bytes
	openWait        = 15 * time.Second
	closeIdleEvery  = 10 * time.Second
)

type server struct {
	allowed *allowed
	dial    func(ctx context.Context, network, address string) (net.Conn, error)
	opens   *limiter.Limiter[string] // streams opened, by the opener's address
	idle    time.Duration

	mu      sync.Mutex
	streams map[string]*stream // by ID
}

func newServer(a *allowed, dial func(ctx context.Context, network, address string) (net.Conn, error)) *server {
	return &server{
		allowed: a,
		dial:    dial,
		opens:   &limiter.Limiter[string]{Size: 10_000, Max: 30, RefillInterval: 2 * time.Second},
		idle:    idleFor,
		streams: map[string]*stream{},
	}
}

// Routes adds what a device calls to carry its connections.
func (s *server) Routes(routes *http.ServeMux) {
	routes.HandleFunc("POST /relay/streams", s.serveOpen)
	routes.HandleFunc("POST /relay/streams/{id}", s.serveSend)
	routes.HandleFunc("GET /relay/streams/{id}", s.servePoll)
	routes.HandleFunc("DELETE /relay/streams/{id}", s.serveClose)
}

// serveOpen connects to the server the device names, e.g.
// {"target":"heyxenon.store:443"}, and answers the stream's ID and the
// address reached: {"id":"…","remote":"23.164.52.36:443"}.
func (s *server) serveOpen(w http.ResponseWriter, r *http.Request) {
	owner := askerOf(r)
	if !s.opens.Allow(owner) {
		http.Error(w, "Too many streams opened. Try again later.", http.StatusTooManyRequests)
		return
	}
	var asked struct {
		Target string `json:"target"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, mostOpenBody)).Decode(&asked); err != nil {
		http.Error(w, "Send the target.", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), openWait)
	defer cancel()
	if !s.allowed.check(ctx, asked.Target) {
		http.Error(w, "The relay connects only to the network's servers.", http.StatusForbidden)
		return
	}
	conn, err := s.dial(ctx, "tcp", asked.Target)
	if err != nil {
		http.Error(w, "Couldn't reach "+asked.Target+".", http.StatusBadGateway)
		return
	}
	st := newStream(conn, owner, s.allowed.host)
	id, added := s.add(st)
	if !added {
		st.close()
		http.Error(w, "Too many streams open. Close one first.", http.StatusTooManyRequests)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"id": id, "remote": conn.RemoteAddr().String()})
}

// add keeps st under a new ID, unless its owner or everyone has as many
// streams open as they may; one lock for both keeps opens at once in bounds.
func (s *server) add(st *stream) (id string, added bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	own := 0
	for _, other := range s.streams {
		if other.owner == st.owner {
			own++
		}
	}
	if len(s.streams) >= mostStreams || own >= mostStreamsEach {
		return "", false
	}
	id = rand.Text()
	s.streams[id] = st
	return id, true
}

// serveSend sends the request's body to the server.
func (s *server) serveSend(w http.ResponseWriter, r *http.Request) {
	st := s.stream(w, r)
	if st == nil {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, mostSent))
	if err != nil {
		http.Error(w, "Send "+strconv.Itoa(mostSent)+" bytes at most at once.", http.StatusRequestEntityTooLarge)
		return
	}
	st.sending.Lock()
	err = st.send(body)
	st.sending.Unlock()
	if errors.Is(err, errNotTheServer) {
		s.drop(r.PathValue("id"))
		http.Error(w, "The relay connects only to the network's servers.", http.StatusForbidden)
		return
	}
	if err != nil {
		s.drop(r.PathValue("id"))
		http.Error(w, "The stream closed.", http.StatusGone)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// servePoll answers what the server sent, waiting for it up to ?wait=
// seconds, or 410 Gone once the server is done and all it sent was polled.
func (s *server) servePoll(w http.ResponseWriter, r *http.Request) {
	st := s.stream(w, r)
	if st == nil {
		return
	}
	if !st.polling.TryLock() {
		http.Error(w, "Poll once at a time.", http.StatusConflict)
		return
	}
	defer st.polling.Unlock()
	polled, done := st.poll(r.Context(), pollWait(r))
	if done {
		s.drop(r.PathValue("id"))
		http.Error(w, "The stream closed.", http.StatusGone)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(polled)
}

// pollWait is how long a poll may wait, from ?wait= seconds.
func pollWait(r *http.Request) time.Duration {
	seconds, err := strconv.Atoi(r.URL.Query().Get("wait"))
	if err != nil || seconds < 0 {
		return longestWait
	}
	return min(time.Duration(seconds)*time.Second, longestWait)
}

func (s *server) serveClose(w http.ResponseWriter, r *http.Request) {
	if s.stream(w, r) == nil {
		return
	}
	s.drop(r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

// stream is the stream the request names, or nil once it answered 404.
func (s *server) stream(w http.ResponseWriter, r *http.Request) *stream {
	s.mu.Lock()
	st := s.streams[r.PathValue("id")]
	s.mu.Unlock()
	if st == nil {
		http.Error(w, "No such stream.", http.StatusNotFound)
	}
	return st
}

func (s *server) drop(id string) {
	s.mu.Lock()
	st := s.streams[id]
	delete(s.streams, id)
	s.mu.Unlock()
	if st != nil {
		st.close()
	}
}

// closeIdle closes the streams no one used for s.idle, every closeIdleEvery.
func (s *server) closeIdle() {
	for range time.Tick(closeIdleEvery) {
		s.dropIdle()
	}
}

func (s *server) dropIdle() {
	then := time.Now().Add(-s.idle)
	var idle []string
	s.mu.Lock()
	for id, st := range s.streams {
		if st.idleSince(then) {
			idle = append(idle, id)
		}
	}
	s.mu.Unlock()
	for _, id := range idle {
		s.drop(id)
	}
	if len(idle) > 0 {
		log.Printf("closed %d idle streams", len(idle))
	}
}

// askerOf is the address of whoever asked: the web server in front adds it
// last to X-Forwarded-For, as everyone comes in through it.
func askerOf(r *http.Request) string {
	forwarded := r.Header.Values("X-Forwarded-For")
	if len(forwarded) == 0 {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		return host
	}
	last := forwarded[len(forwarded)-1]
	return strings.TrimSpace(last[strings.LastIndex(last, ",")+1:])
}
