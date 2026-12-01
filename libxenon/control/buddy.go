package control

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/heyxenon/xenon/libxenon/internal/sqlite"
	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/network"
)

// Op is one thing the app's Bluetooth does to the device with Bluetooth name
// Name, e.g. {"do":"send","name":"iPhone","reports":[{"id":1,"data":"AAAEAAAAAAA="}]}.
// Do is pair (as Descriptor says), forget, link (connect as Descriptor says),
// send, unlink, or ring: Bell to the iPhones subscribed to the doorbell,
// returning once one writes Answer back, or after 10 s.
type Op struct {
	Do         string   `json:"do"`
	Name       string   `json:"name,omitempty"`
	Descriptor []byte   `json:"descriptor"`
	Reports    []Report `json:"reports"`
	Bell       string   `json:"bell,omitempty"`
	Answer     string   `json:"answer,omitempty"`
	Device     string   `json:"device,omitempty"` // the iPhone rung, by its network name, for what the app says
}

// Buddy is this device as other devices' Bluetooth keyboard and mouse, and
// as the device others press on.
type Buddy struct {
	node  *network.Node
	db    *gorm.DB // whom it is paired with, kept across restarts
	radio func(Op) error
	self  func(Input) error // presses on this device itself

	pairing sync.Mutex // held while a Pair waits for its person
	// learning is held while LearnBells runs; listedBy is which keyboards
	// listed this device among their pairings when it last ran.
	learning sync.Mutex
	listedBy map[string]bool
	mu       sync.Mutex
	keys     held // on the linked device
	hand     hand // on the linked device
	// unlinks once nothing was pressed for idleLink
	idle *time.Timer

	// stopMu guards stopServing apart from mu, which a long press holds.
	stopMu      sync.Mutex
	stopServing context.CancelFunc // ends the control served now; nil when none is
}

// pairing is one device this device is the buddy of.
type pairing struct {
	Device string `gorm:"primaryKey"`
	Name   string // its Bluetooth name, which an iPhone can't tell itself
	Secret []byte // what its doorbell's rings are signed with (bell.go)
	// Platform is its platform when paired, for when it tells none: an iPhone
	// whose xenon iOS paused still needs the pointer, not a finger.
	Platform network.Platform
}

// NewBuddy is node's buddy, remembering in <dir>/control.db whom it is paired
// with. radio has the app's Bluetooth do an op and self has the app press on
// this device, each returning when it is done.
func NewBuddy(node *network.Node, dir string, radio func(Op) error, self func(Input) error) (*Buddy, error) {
	db, err := sqlite.Open(filepath.Join(dir, "control.db"))
	if err != nil {
		return nil, err
	}
	if err := db.AutoMigrate(&pairing{}); err != nil {
		return nil, err
	}
	b := &Buddy{node: node, db: db, radio: radio, self: self, listedBy: map[string]bool{}}
	return b, b.publish()
}

// Press presses in on target, linking to it first if this device is linked
// to none or another. A release lets go of everything and unlinks, and so
// does pressing nothing for idleLink.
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
	b.touched(target)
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

// touched starts the idleLink wait over, after which target is unlinked. A
// wait that ran out while a press held b.mu is no longer b.idle and does
// nothing.
func (b *Buddy) touched(target string) {
	if b.idle != nil {
		b.idle.Stop()
	}
	var idle *time.Timer
	idle = time.AfterFunc(idleLink, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.idle == idle && b.node.StateOf(b.node.Name).LinkedTo == target {
			b.unlink(target)
		}
	})
	b.idle = idle
}

func (b *Buddy) link(linked, target string) error {
	if linked != "" {
		if err := b.unlink(linked); err != nil {
			return err
		}
	}
	name, err := b.bluetoothOf(target)
	if err != nil {
		return err
	}
	touch := b.node.StateOf(b.node.Name).Touch
	if err := b.radio(Op{Do: "link", Name: name, Descriptor: descriptor(touch)}); err != nil {
		return err
	}
	b.keys, b.hand = held{}, handOn(touch, b.platformOf(target))
	b.node.SetState(func(s *network.State) { s.LinkedTo = target })
	return b.send(target, stroke{cleared, keyPause, linkRest})
}

// platformOf is target's platform: from its state while it tells one, else
// as remembered when it was paired.
func (b *Buddy) platformOf(target string) network.Platform {
	if platform := b.node.StateOf(target).Platform; platform != "" {
		return platform
	}
	var p pairing
	b.db.Limit(1).Find(&p, "device = ?", target)
	return p.Platform
}

func (b *Buddy) unlink(linked string) error {
	defer b.node.SetState(func(s *network.State) { s.LinkedTo = "" })
	name, err := b.bluetoothOf(linked)
	if err != nil {
		return err
	}
	sent := b.radio(Op{Do: "send", Name: name, Reports: b.hand.released()})
	return errors.Join(sent, b.radio(Op{Do: "unlink", Name: name}))
}

// send sends s's reports to target one at a time with its waits.
func (b *Buddy) send(target string, s stroke) error {
	name, err := b.bluetoothOf(target)
	if err != nil {
		return err
	}
	for _, report := range s.reports {
		if err := b.radio(Op{Do: "send", Name: name, Reports: []Report{report}}); err != nil {
			return err
		}
		time.Sleep(s.pause)
	}
	time.Sleep(s.rest)
	return nil
}

// Pair pairs a buddy with device, found by its Bluetooth name, as its
// keyboard and mouse: this device, or via when it names another. It returns
// once the person accepted on both. Without a name, the device pairs from its
// own Bluetooth settings, and goes by device after.
func (b *Buddy) Pair(ctx context.Context, device, bluetooth, via string) error {
	if via != "" && via != b.node.Name {
		ctx, cancel := context.WithTimeout(ctx, pairWait)
		defer cancel()
		return answered(via, b.node.Call(ctx, via, "POST", pairPath+device, bluetooth, nil))
	}
	if strings.TrimSpace(bluetooth) == "" {
		// The app takes whichever device pairs from its side now, under device.
		bluetooth = device
	}
	// A second tap on Pair would wait behind the first and start over once
	// it ends, so it is told the first still waits instead.
	if !b.pairing.TryLock() {
		return &words.Word{Key: "bluetooth.pairing_waits", Args: words.Args{"device": device}}
	}
	defer b.pairing.Unlock()
	// A device not heard from yet is tried: it may be one this device can be
	// the keyboard of.
	platform := b.node.StateOf(device).Platform
	if platform != "" && !canBeKeyboard(b.node.StateOf(b.node.Name).Platform, platform) {
		return &words.Word{Key: "bluetooth.cant_be_keyboard"}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	touch := b.node.StateOf(b.node.Name).Touch
	if err := b.radio(Op{Do: "pair", Name: bluetooth, Descriptor: descriptor(touch)}); err != nil {
		return err
	}
	return b.paired(device, bluetooth, platform)
}

// Forget removes a buddy's pairing with device on the buddy's side: this
// device, or via when it names another; its person forgets the buddy in their
// own Bluetooth settings. The buddy stops being its buddy even when its
// Bluetooth won't let go, which the error then says.
func (b *Buddy) Forget(ctx context.Context, device, via string) error {
	if via != "" && via != b.node.Name {
		ctx, cancel := context.WithTimeout(ctx, pairWait)
		defer cancel()
		return answered(via, b.node.Call(ctx, via, "POST", forgetPath+device, nil, nil))
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	name, err := b.bluetoothOf(device)
	if err != nil {
		return err
	}
	err = b.radio(Op{Do: "forget", Name: name})
	b.node.SetState(func(s *network.State) {
		if s.LinkedTo == device {
			s.LinkedTo = ""
		}
	})
	return errors.Join(b.unpaired(device), err)
}

// answered is err from asking via, in words when via never answered.
func answered(via string, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &words.Word{Key: "control.no_answer", Args: words.Args{"device": via}}
	}
	return err
}

// Close lets go of the device this one is linked to, stops the idle wait and
// closes what it remembers.
func (b *Buddy) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.idle != nil {
		b.idle.Stop()
	}
	var unlinked error
	if linked := b.node.StateOf(b.node.Name).LinkedTo; linked != "" {
		unlinked = b.unlink(linked)
	}
	db, err := b.db.DB()
	if err != nil {
		return errors.Join(unlinked, err)
	}
	return errors.Join(unlinked, db.Close())
}

// bluetoothOf is the Bluetooth name device was paired by.
func (b *Buddy) bluetoothOf(device string) (string, error) {
	var p pairing
	if b.db.Limit(1).Find(&p, "device = ?", device); p.Name == "" {
		return "", &words.Word{Key: "bluetooth.not_paired", Args: words.Args{"device": device}}
	}
	return p.Name, nil
}

// paired remembers this device is paired with device, of platform when known.
func (b *Buddy) paired(device, bluetooth string, platform network.Platform) error {
	// Pairing again keeps the doorbell's secret, which the device has already.
	if err := b.db.Where(pairing{Device: device}).Assign(pairing{Name: bluetooth, Platform: platform}).FirstOrCreate(&pairing{}).Error; err != nil {
		return err
	}
	return b.publish()
}

// LearnPlatforms remembers the platform each paired peer tells, so a pairing
// made before platforms were kept learns it once the peer is heard from.
func (b *Buddy) LearnPlatforms(peers []network.Peer) {
	for _, p := range peers {
		if p.State.Platform != "" {
			b.db.Model(&pairing{}).Where("device = ? AND platform <> ?", p.Name, p.State.Platform).Update("platform", p.State.Platform)
		}
	}
}

// unpaired forgets that this device is paired with device.
func (b *Buddy) unpaired(device string) error {
	if err := b.db.Delete(&pairing{Device: device}).Error; err != nil {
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
