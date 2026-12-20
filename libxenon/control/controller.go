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
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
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
	selfPresses map[string]func(Input) error
}

// NewController is node's controller, pressing through buddy when this
// device presses; ended hears when control of a target ends.
func NewController(node *network.Node, buddy *Buddy, ended func(target string)) *Controller {
	return &Controller{node: node, buddy: buddy, ended: ended, conns: map[string]*websocket.Conn{}, selfPresses: map[string]func(Input) error{}}
}

// Control starts pressing on target through the first of route's tries
// that works.
func (c *Controller) Control(ctx context.Context, target string) error {
	peers, err := c.node.Peers(ctx)
	if err != nil {
		return err
	}
	me := network.Peer{Name: c.node.Name, Online: true, State: c.node.StateOf(c.node.Name)}
	tries, by := route(me.Name, target, append(peers, me))
	switch {
	case by != "":
		return &words.Word{Key: "control.someone_pressing", Args: words.Args{"controller": c.node.Label(by), "device": c.node.Label(target)}}
	case len(tries) == 0:
		return &words.Word{Key: "control.cant_press", Args: words.Args{"device": c.node.Label(target)}}
	}
	for _, to := range tries {
		err = c.start(ctx, target, to)
		if err == nil {
			return nil
		}
	}
	return err
}

// start presses on target through to: on this device when to is only it (a
// self press, with no socket), else through whichever device answers first.
func (c *Controller) start(ctx context.Context, target string, to []string) error {
	if slices.Equal(to, []string{c.node.Name}) {
		return c.local(target)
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
	press := c.selfPresses[target]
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

// Controls reports whether this device presses on target now.
func (c *Controller) Controls(target string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conns[target] != nil || c.selfPresses[target] != nil
}

// Release stops pressing on target; the device pressing lets go of
// everything.
func (c *Controller) Release(target string) {
	c.mu.Lock()
	conn := c.conns[target]
	press := c.selfPresses[target]
	delete(c.selfPresses, target)
	c.mu.Unlock()
	if press != nil { // self press
		c.buddy.serving(nil)
		c.buddy.letGo(target)
		c.ended(target)
	}
	if conn != nil {
		conn.Close(websocket.StatusNormalClosure, "")
	}
}

// Close stops pressing on every target.
func (c *Controller) Close() {
	c.mu.Lock()
	var targets []string
	for target := range c.conns {
		targets = append(targets, target)
	}
	for target := range c.selfPresses {
		targets = append(targets, target)
	}
	c.mu.Unlock()
	for _, target := range targets {
		c.Release(target)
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
			conn, resp, err := websocket.Dial(ctx, c.node.URL(device, pressPath+target),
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
// buddy, with no socket; Press sends each Input straight to it and Release
// lets go.
func (c *Controller) local(target string) error {
	press, err := c.buddy.open(c.node.Name, target)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.selfPresses[target] = press
	c.mu.Unlock()
	c.buddy.serving(func() { c.Release(target) }) // so the person's Stop ends it too
	return nil
}

// keepAlive pings c every pingEvery and closes it when an answer takes over pingWait,
// until ctx ends. tsnet alone notices a device that dropped off only after
// about two hours, and a buddy would hold its keys down that long.
func keepAlive(ctx context.Context, c *websocket.Conn) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(pingEvery):
		}
		pinging, cancel := context.WithTimeout(ctx, pingWait)
		err := c.Ping(pinging)
		cancel()
		if err != nil {
			_ = c.CloseNow()
			return
		}
	}
}
