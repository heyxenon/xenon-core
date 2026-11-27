// Package bindtest has a bind.Host for tests.
package bindtest

import "errors"

// Host is a bind.Host with no device behind it: no Bluetooth, nothing to press and no screens to watch.
type Host struct{}

func (Host) Event(topic, body string) {}
func (Host) Radio(string) error       { return errors.New("no Bluetooth in tests") }
func (Host) Press(string) error       { return errors.New("nothing to press in tests") }
func (Host) Frame(string, []byte)     {}
