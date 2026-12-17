package main

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"
)

const (
	pieceSize     = 16 << 10  // what the relay reads from a server at once
	piecesWaiting = 64        // pieces read and not yet polled, before it stops reading
	mostPolled    = 64 << 10  // a poll answers with about this much at most
	mostSent      = 64 << 10  // what a device sends in one request
	mostCarried   = 256 << 20 // what a stream carries each way before the relay closes it
	writeWait     = 10 * time.Second
)

// stream is a connection to a server that a device reads and writes
// through the relay.
type stream struct {
	conn  net.Conn
	owner string      // the address that opened it
	name  string      // the server its TLS hello must name
	in    chan []byte // read from the server, not yet polled; closed once the server is done
	gone  chan struct{}

	polling sync.Mutex // one poll at a time keeps the bytes in order
	sending sync.Mutex // so does one send at a time, which hello and greeted need too
	hello   []byte     // sent, and held back until it names the server
	greeted bool

	mu      sync.Mutex
	used    time.Time
	carried int // bytes sent to the server
	closed  bool
}

func newStream(conn net.Conn, owner, name string) *stream {
	st := &stream{conn: conn, owner: owner, name: name, in: make(chan []byte, piecesWaiting), gone: make(chan struct{}), used: time.Now()}
	go st.read()
	return st
}

// read reads what the server sends until it is done or the stream closes,
// waiting for the device to poll when piecesWaiting pieces wait.
func (st *stream) read() {
	defer close(st.in)
	received := 0
	for received < mostCarried {
		piece := make([]byte, pieceSize)
		n, err := st.conn.Read(piece)
		if n > 0 {
			received += n
			select {
			case st.in <- piece[:n]:
			case <-st.gone:
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// poll waits up to wait for what the server sent, and returns about
// mostPolled of it at most. done is true once the server is done and all it
// sent was polled.
func (st *stream) poll(ctx context.Context, wait time.Duration) (polled []byte, done bool) {
	st.touch()
	defer st.touch()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case piece, ok := <-st.in:
		if !ok {
			return nil, true
		}
		polled = piece
	case <-timer.C:
		return nil, false
	case <-ctx.Done():
		return nil, false
	}
	for len(polled) < mostPolled {
		select {
		case piece, ok := <-st.in:
			if !ok {
				return polled, false // done comes with the next poll
			}
			polled = append(polled, piece...)
		default:
			return polled, false
		}
	}
	return polled, false
}

var (
	errCarriedEnough = errors.New("the stream carried all it may")
	errNotTheServer  = errors.New("the stream's TLS hello names another server")
)

// send writes b to the server once the TLS hello it starts with names the
// allowed server: the web server there serves other sites too, and trusts a
// connection from its own address as local.
func (st *stream) send(b []byte) error {
	st.mu.Lock()
	st.used = time.Now()
	st.carried += len(b)
	over := st.carried > mostCarried
	st.mu.Unlock()
	if over {
		return errCarriedEnough
	}
	if !st.greeted {
		st.hello = append(st.hello, b...)
		name, complete, err := serverName(st.hello)
		if err != nil || complete && name != st.name {
			return errNotTheServer
		}
		if !complete {
			return nil
		}
		b, st.hello, st.greeted = st.hello, nil, true
	}
	_ = st.conn.SetWriteDeadline(time.Now().Add(writeWait))
	_, err := st.conn.Write(b)
	return err
}

func (st *stream) touch() {
	st.mu.Lock()
	st.used = time.Now()
	st.mu.Unlock()
}

// idleSince reports whether nothing used the stream since then.
func (st *stream) idleSince(then time.Time) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.used.Before(then)
}

func (st *stream) close() {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.closed {
		return
	}
	st.closed = true
	close(st.gone)
	st.conn.Close()
}
