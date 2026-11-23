package control

import (
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/heyxenon/xenon/libxenon/network"
)

// Op is one thing the app's Bluetooth does to the device with Bluetooth name
// Name, e.g. {"do":"send","name":"iPhone","reports":[{"id":1,"data":"AAAEAAAAAAA="}]}.
// Do is link (connect as Descriptor says), send, or unlink.
type Op struct {
	Do         string   `json:"do"`
	Name       string   `json:"name"`
	Descriptor []byte   `json:"descriptor"`
	Reports    []Report `json:"reports"`
}

// Buddy is this device as other devices' Bluetooth keyboard and mouse.
type Buddy struct {
	node  *network.Node
	db    *gorm.DB // whom it is paired with, kept across restarts
	radio func(Op) error
	self  func(Input) error // presses on this device itself

	mu   sync.Mutex
	keys held // on the linked device
	hand hand // on the linked device
}

// pairing is one device this device is the buddy of.
type pairing struct {
	Device string `gorm:"primaryKey"`
}

// NewBuddy is node's buddy, remembering in <dir>/control.db whom it is paired
// with. radio has the app's Bluetooth do an op and self has the app press on
// this device; each returns when it is done.
func NewBuddy(node *network.Node, dir string, radio func(Op) error, self func(Input) error) (*Buddy, error) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "control.db")), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		return nil, err
	}
	if err := db.AutoMigrate(&pairing{}); err != nil {
		return nil, err
	}
	b := &Buddy{node: node, db: db, radio: radio, self: self}
	return b, b.publish()
}

// Press presses in on target, linking to it first if this device is linked
// to none or another. A release lets go of everything and unlinks.
func (b *Buddy) Press(target string, in Input) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	linked := b.node.StateOf(b.node.Name).LinkedTo
	if in.Release {
		if linked != target {
			return nil
		}
		return b.unlink(linked)
	}
	if linked != target {
		if err := b.link(linked, target); err != nil {
			return err
		}
	}
	strokes, err := b.strokes(in)
	if err != nil {
		return err
	}
	for _, s := range strokes {
		if err := b.send(target, s); err != nil {
			return err
		}
	}
	return nil
}

// strokes is what in presses on the linked device. Only the first finger
// presses: a touchscreen here has one.
func (b *Buddy) strokes(in Input) ([]stroke, error) {
	switch {
	case in.Text != "":
		reports, err := typed(in.Text)
		b.keys = held{} // typing lets go of every key at its end
		return []stroke{{reports, keyPause, 0}}, err
	case in.Key != nil:
		reports, err := b.keys.key(*in.Key)
		return []stroke{{reports, keyPause, 0}}, err
	case in.Mouse != nil:
		m := in.Mouse
		return append(b.hand.pointed(m.X, m.Y, m.Buttons), b.hand.wheeled(m.Wheel)...), nil
	case in.Touch != nil && in.Touch.Finger == 0:
		var down byte
		if in.Touch.Down {
			down = 1
		}
		return b.hand.pointed(in.Touch.X, in.Touch.Y, down), nil
	}
	return nil, nil
}

func (b *Buddy) link(linked, target string) error {
	if linked != "" {
		if err := b.unlink(linked); err != nil {
			return err
		}
	}
	touch := b.node.StateOf(b.node.Name).Touch
	if err := b.radio(Op{Do: "link", Name: b.node.StateOf(target).Bluetooth, Descriptor: descriptor(touch)}); err != nil {
		return err
	}
	b.keys, b.hand = held{}, handOn(touch, b.node.StateOf(target).Platform)
	b.node.SetState(func(s *network.State) { s.LinkedTo = target })
	return b.send(target, stroke{cleared, keyPause, linkRest})
}

func (b *Buddy) unlink(linked string) error {
	name := b.node.StateOf(linked).Bluetooth
	sent := b.radio(Op{Do: "send", Name: name, Reports: b.hand.released()})
	err := b.radio(Op{Do: "unlink", Name: name})
	b.node.SetState(func(s *network.State) { s.LinkedTo = "" })
	return errors.Join(sent, err)
}

// send sends s's reports to target one at a time with its waits.
func (b *Buddy) send(target string, s stroke) error {
	name := b.node.StateOf(target).Bluetooth
	for _, report := range s.reports {
		if err := b.radio(Op{Do: "send", Name: name, Reports: []Report{report}}); err != nil {
			return err
		}
		time.Sleep(s.pause)
	}
	time.Sleep(s.rest)
	return nil
}

// paired remembers that this device is paired with device.
func (b *Buddy) paired(device string) error {
	if err := b.db.Save(&pairing{device}).Error; err != nil {
		return err
	}
	return b.publish()
}

// unpaired forgets that this device is paired with device.
func (b *Buddy) unpaired(device string) error {
	if err := b.db.Delete(&pairing{device}).Error; err != nil {
		return err
	}
	return b.publish()
}

// publish tells the other devices whom this device is paired with, sorted
// and nil when none.
func (b *Buddy) publish() error {
	var buddyFor []string
	if err := b.db.Model(&pairing{}).Order("device").Pluck("device", &buddyFor).Error; err != nil {
		return err
	}
	if len(buddyFor) == 0 {
		buddyFor = nil
	}
	b.node.SetState(func(s *network.State) { s.BuddyFor = buddyFor })
	return nil
}
