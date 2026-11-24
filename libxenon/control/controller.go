package control

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/heyxenon/xenon/libxenon/network"
)

// Controller is this device pressing on others: one socket per target it
// controls, to the target itself or to its buddy.
type Controller struct {
	node  *network.Node
	ended func(target string) // the socket closed: let go, refused or gone

	mu    sync.Mutex
	conns map[string]*websocket.Conn // by target
}

// NewController is node's controller; ended hears when control of a target
// ends.
func NewController(node *network.Node, ended func(target string)) *Controller {
	return &Controller{node: node, ended: ended, conns: map[string]*websocket.Conn{}}
}

// Control starts pressing on target through whichever device Route names
// first answers.
func (c *Controller) Control(ctx context.Context, target string) error {
	to, by, err := c.node.Route(ctx, target)
	switch {
	case err != nil:
		return err
	case by != "":
		return fmt.Errorf("%s is pressing on %s now", by, target)
	case len(to) == 0:
		return fmt.Errorf("nothing can press on %s now", target)
	}
	conn, err := c.race(ctx, target, to)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.conns[target] = conn
	c.mu.Unlock()
	// CloseRead reads the buddy's pings for us and ends with the socket.
	ended := conn.CloseRead(context.Background())
	go keepAlive(ended, conn)
	go func() {
		<-ended.Done()
		c.mu.Lock()
		if c.conns[target] == conn {
			delete(c.conns, target)
		}
		c.mu.Unlock()
		c.ended(target)
	}()
	return nil
}

// Press sends in to the device pressing on target.
func (c *Controller) Press(ctx context.Context, target string, in Input) error {
	c.mu.Lock()
	conn := c.conns[target]
	c.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("this device isn't controlling %s", target)
	}
	return wsjson.Write(ctx, conn, in)
}

// Release stops pressing on target; the device pressing lets go of
// everything.
func (c *Controller) Release(target string) {
	c.mu.Lock()
	conn := c.conns[target]
	c.mu.Unlock()
	if conn != nil {
		conn.Close(websocket.StatusNormalClosure, "")
	}
}

// race dials every device in to at once and keeps the first that answers;
// the rest are closed as they answer.
func (c *Controller) race(ctx context.Context, target string, to []string) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second) // a Bluetooth link takes up to about 11 s
	type dialed struct {
		conn *websocket.Conn
		err  error
	}
	answers := make(chan dialed, len(to))
	for _, device := range to {
		go func() {
			conn, resp, err := websocket.Dial(ctx, c.node.URL(device, "/press/"+target),
				&websocket.DialOptions{HTTPClient: c.node.HTTPClient()})
			if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
				if said, _ := io.ReadAll(resp.Body); len(bytes.TrimSpace(said)) > 0 { // the device says why in plain words
					err = errors.New(string(bytes.TrimSpace(said)))
				}
			}
			answers <- dialed{conn, err}
		}()
	}
	var errs []error
	for left := len(to); left > 0; left-- {
		a := <-answers
		if a.err != nil {
			errs = append(errs, a.err)
			continue
		}
		go func() { // close the late ones, then the dials' context
			for range left - 1 {
				if late := <-answers; late.conn != nil {
					late.conn.Close(websocket.StatusNormalClosure, "another device answered first")
				}
			}
			cancel()
		}()
		return a.conn, nil
	}
	cancel()
	return nil, errors.Join(errs...)
}
