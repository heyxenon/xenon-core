// Package bindtest has a bind.Host for tests.
package bindtest

import "errors"

// Host is a bind.Host with no device behind it: no Bluetooth, nothing to press, no screens to watch, no browser and no secrets.
type Host struct{}

func (Host) Event(topic, body string)       {}
func (Host) Radio(string) error             { return errors.New("no Bluetooth in tests") }
func (Host) Press(string) error             { return errors.New("nothing to press in tests") }
func (Host) Frame(string, []byte)           {}
func (Host) OpenURL(string) error           { return errors.New("no browser in tests") }
func (Host) Secret(string) (string, error)  { return "", nil }
func (Host) SetSecret(string, string) error { return errors.New("no secrets in tests") }
