package plugins

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Signal sets off the plugins that wait for its name, on the device it is
// sent to: from a plugin or the model on any device, or from a Shortcut,
// another app or the command line on this one.
type Signal struct {
	Name       string `json:"name"`
	Text       string `json:"text,omitempty"`
	From       string `json:"from,omitempty"`       // the device that sent it, or shortcut, app, an app's package or command_line
	Hop        int    `json:"hop,omitempty"`        // how many plugins in a row led to it
	FromNotice bool   `json:"fromNotice,omitempty"` // a run that a notice set off sent it, so the runs it sets off keep to this device
}

func (s Signal) check() error {
	if strings.TrimSpace(s.Name) == "" {
		return errors.New("A signal needs a name, such as leaving-home.")
	}
	return nil
}

// Hear sets off this device's plugins that wait for s.
func (p *Plugins) Hear(ctx context.Context, s Signal) error {
	if err := s.check(); err != nil {
		return err
	}
	e := Event{"kind": "signal", "name": s.Name, "from": s.From}
	if s.Text != "" {
		e["text"] = s.Text
	}
	// The plugins it sets off outlive whoever sent it.
	return p.startAll(context.WithoutCancel(ctx), []Event{e}, trigger{Hop: max(s.Hop, p.chain.hopNow()), FromNotice: s.FromNotice})
}

// SendSignal sends s to device's plugins: here when device is this one or
// "", and otherwise through its route, which names this device as the
// sender.
func (p *Plugins) SendSignal(ctx context.Context, device string, s Signal) error {
	if p.isHere(device) {
		s.From = p.here()
		return p.Hear(ctx, s)
	}
	if err := s.check(); err != nil {
		return err
	}
	return p.Call(ctx, device, "POST", "/plugins/signal", s, nil)
}

// signalFor sends the signal a plugin's call to signal describes, one more
// in its chain, to the plugin's own device when it names none. A run that a
// notice set off signals only its own device.
func (p *Plugins) signalFor(ctx context.Context, l limits, args map[string]any) error {
	name, _ := args["name"].(string)
	device, _ := args["device"].(string)
	text, _ := args["text"].(string)
	home := l.Device
	if home == "" {
		home = p.here()
	}
	if device == "" {
		device = home
	}
	if l.FromNotice && device != home {
		return fmt.Errorf("%s was set off by a notice, so it signals only its own device, and what the notice said stays there.", l.Title)
	}
	return p.SendSignal(ctx, device, Signal{Name: name, Text: text, Hop: l.Hop + 1, FromNotice: l.FromNotice})
}
