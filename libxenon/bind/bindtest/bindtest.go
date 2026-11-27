// Package bindtest has a bind.Host for tests.
package bindtest

import (
	"errors"
	"sync"
)

// Host is a bind.Host with no device behind it: no Bluetooth, nothing to
// press, no screens to watch and no browser. It keeps secrets in memory.
type Host struct {
	secrets sync.Map
}

func (*Host) Event(topic, body string) {}
func (*Host) Radio(string) error       { return errors.New("no Bluetooth in tests") }
func (*Host) Press(string) error       { return errors.New("nothing to press in tests") }
func (*Host) Frame(string, []byte)     {}
func (*Host) OpenURL(string) error     { return errors.New("no browser in tests") }

func (h *Host) Secret(name string) (string, error) {
	secret, _ := h.secrets.Load(name)
	s, _ := secret.(string)
	return s, nil
}

func (h *Host) SetSecret(name, secret string) error {
	h.secrets.Store(name, secret)
	return nil
}
