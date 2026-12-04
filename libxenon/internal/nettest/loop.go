package nettest

import (
	"encoding/json"
	"sync"
	"testing"
)

// Loop is one end of a peer link between two devices in one process: what
// one sends, the other handles, in order.
type Loop struct {
	peer     *Loop
	name     string
	in       chan loopMessage
	quit     chan struct{}
	mu       sync.Mutex
	handlers map[string]func(string, json.RawMessage)
	closed   []func(string)
	up       bool
}

type loopMessage struct {
	kind string
	body json.RawMessage
}

// NewLoop gives the two ends of a link between devices named a and b.
func NewLoop(t *testing.T, a, b string) (*Loop, *Loop) {
	quit := make(chan struct{})
	one, two := newLoopEnd(a, quit), newLoopEnd(b, quit)
	one.peer, two.peer = two, one
	t.Cleanup(func() { close(quit) })
	go one.deliver()
	go two.deliver()
	return one, two
}

func newLoopEnd(name string, quit chan struct{}) *Loop {
	return &Loop{name: name, quit: quit, in: make(chan loopMessage, 1024), handlers: map[string]func(string, json.RawMessage){}, up: true}
}

func (l *Loop) deliver() {
	for {
		select {
		case m := <-l.in:
			l.mu.Lock()
			handle := l.handlers[m.kind]
			l.mu.Unlock()
			if handle != nil {
				handle(l.peer.name, m.body)
			}
		case <-l.quit:
			return
		}
	}
}

// Send sends the other end a message, unless the link is cut.
func (l *Loop) Send(_, kind string, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	l.mu.Lock()
	up := l.up
	l.mu.Unlock()
	if up {
		select {
		case l.peer.in <- loopMessage{kind, body}:
		case <-l.quit:
		}
	}
	return nil
}

func (l *Loop) Handle(kind string, handle func(from string, body json.RawMessage)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.handlers[kind] = handle
}

func (l *Loop) OnLink(_, closed func(device string)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = append(l.closed, closed)
}

// Linked names the other device while the link is up.
func (l *Loop) Linked() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.up {
		return nil
	}
	return []string{l.peer.name}
}

// Cut closes the link, which both devices hear of.
func (l *Loop) Cut() {
	for _, end := range []*Loop{l, l.peer} {
		end.mu.Lock()
		end.up = false
		closed := end.closed
		end.mu.Unlock()
		for _, f := range closed {
			if f != nil {
				f(end.peer.name)
			}
		}
	}
}
