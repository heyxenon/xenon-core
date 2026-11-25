package control

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/heyxenon/xenon/libxenon/network"
)

// Controller is this device pressing on others: one socket per target it
// controls, to the target itself or to its buddy, or none when this device
// presses itself.
type Controller struct {
	node  *network.Node
	buddy *Buddy
	ended func(target string) // the socket closed: let go, refused or gone

	mu    sync.Mutex
	conns map[string]*websocket.Conn // by target
	// Self press: targets this device presses with no socket, on itself or
	// as their buddy.
	own map[string]func(Input) error
}

// NewController is node's controller, pressing through buddy when this
// device presses; ended hears when control of a target ends.
func NewController(node *network.Node, buddy *Buddy, ended func(target string)) *Controller {
	return &Controller{node: node, buddy: buddy, ended: ended, conns: map[string]*websocket.Conn{}, own: map[string]func(Input) error{}}
}

// Control starts pressing on target through whichever device route names
// first answers.
func (c *Controller) Control(ctx context.Context, target string) error {
	peers, err := c.node.Peers(ctx)
	if err != nil {
		return err
	}
	me := network.Peer{Name: c.node.Name, Online: true, State: c.node.StateOf(c.node.Name)}
	to, by := route(target, append(peers, me))
	switch {
	case by != "":
		return fmt.Errorf("%s is pressing on %s now", by, target)
	case len(to) == 0:
		return fmt.Errorf("nothing can press on %s now", target)
	}
	// Self press: route lists a target that presses on itself first, and it
	// is tried alone; its buddies press for it only if it can't.
	if to[0] == target {
		err := c.start(ctx, target, []string{target})
		buddies := to[1:]
		if err == nil || len(buddies) == 0 {
			return err
		}
		to = buddies
	}
	return c.start(ctx, target, to)
}

// start presses on target through to: on this device when it is in to, else
// through whichever device answers first.
func (c *Controller) start(ctx context.Context, target string, to []string) error {
	// Self press: this device presses, on itself or as the target's buddy,
	// with no socket; the other devices are dialled only if it can't.
	if slices.Contains(to, c.node.Name) {
		err := c.local(target)
		var others []string
		for _, d := range to {
			if d != c.node.Name {
				others = append(others, d)
			}
		}
		if err == nil || len(others) == 0 {
			return err
		}
		to = others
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
	press := c.own[target]
	c.mu.Unlock()
	if press != nil { // self press
		err := press(in)
		if err != nil {
			c.Release(target) // as the device at the far end of a socket would
		}
		return err
	}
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
	press := c.own[target]
	delete(c.own, target)
	c.mu.Unlock()
	if press != nil { // self press
		c.buddy.letGo(target)
		c.ended(target)
	}
	if conn != nil {
		conn.Close(websocket.StatusNormalClosure, "")
	}
}

// race dials every device in to at once and keeps the first that answers;
// the rest are closed as they answer.
func (c *Controller) race(ctx context.Context, target string, to []string) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, raceWait)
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

// local is a self press: this device presses on target, on itself or as its
// buddy, with serve's steps and no socket.
func (c *Controller) local(target string) error {
	b := c.buddy
	// 1. Claim this device, so nobody else presses here meanwhile.
	if !b.take(c.node.Name) {
		return errors.New("Another device is pressing here now.")
	}
	// 2. Press on itself, or as the target's Bluetooth keyboard.
	press := b.self
	if target != c.node.Name {
		press = func(in Input) error { return b.Press(target, in) }
	}
	// 3. An empty Input links the keyboard, or checks the presser is on.
	if err := press(Input{}); err != nil {
		b.letGo(target)
		return err
	}
	// 4. Press sends each Input straight to press; Release lets go.
	c.mu.Lock()
	c.own[target] = press
	c.mu.Unlock()
	return nil
}
