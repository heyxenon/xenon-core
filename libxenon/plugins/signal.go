package plugins

import (
	"context"
	"errors"
	"strings"
)

// Signal sets off the plugins that wait for its name, on the device it is
// sent to: from a plugin or the model on any device, or from a Shortcut or
// another app on this one.
type Signal struct {
	Name string `json:"name"`
	Text string `json:"text,omitempty"`
	From string `json:"from,omitempty"` // the device, or what on it, that sent it
	Hop  int    `json:"hop,omitempty"`  // how many plugins in a row led to it
}

// Hear sets off this device's plugins that wait for s.
func (p *Plugins) Hear(ctx context.Context, s Signal) error {
	if strings.TrimSpace(s.Name) == "" {
		return errors.New("A signal needs a name, such as leaving-home.")
	}
	e := Event{"kind": "signal", "name": s.Name, "from": s.From}
	if s.Text != "" {
		e["text"] = s.Text
	}
	// The plugins it sets off outlive whoever sent it.
	return p.startAll(context.WithoutCancel(ctx), []Event{e}, max(s.Hop, p.chain.hopNow()))
}

// SendSignal sends s to device, this one when device is "".
func (p *Plugins) SendSignal(ctx context.Context, device string, s Signal) error {
	if strings.TrimSpace(s.Name) == "" {
		return errors.New("A signal needs a name, such as leaving-home.")
	}
	return p.Send(ctx, device, s)
}

// signalFor sends the signal a plugin's call to signal describes, one more
// in its chain.
func (p *Plugins) signalFor(ctx context.Context, l limits, args map[string]any) error {
	name, _ := args["name"].(string)
	device, _ := args["device"].(string)
	text, _ := args["text"].(string)
	return p.SendSignal(ctx, device, Signal{Name: name, Text: text, Hop: l.Hop + 1})
}
