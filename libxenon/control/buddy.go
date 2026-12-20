package control

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/heyxenon/xenon-core/libxenon/internal/sqlite"
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// Op is one thing the app's Bluetooth does, to Device by its network name,
// e.g. {"do":"send","device":"iphone","reports":[{"id":1,"data":"AAAEAAAAAAA="}]}.
//
// The keyboard: show keeps it ready, as Descriptor says, for a device's
// person to pair with in its own Bluetooth settings; link connects to the
// bond known as Device, send sends it Reports, and unlink lets it go.
//
// The doorbell: ring sends Bell to the devices subscribed to it and returns
// once one writes Answer back, or after 10 s; know rings too, and then knows
// the bond whose link answered as Device, or fails when none did.
type Op struct {
	Do         string   `json:"do"`
	Device     string   `json:"device,omitempty"`
	Descriptor []byte   `json:"descriptor,omitempty"`
	Reports    []Report `json:"reports,omitempty"`
	Bell       string   `json:"bell,omitempty"`
	Answer     string   `json:"answer,omitempty"`
}

// Buddy is this device as other devices' Bluetooth keyboard and mouse, and
// as the device others press on.
type Buddy struct {
	node  *network.Node
	db    *gorm.DB // whom it is paired with, kept across restarts
	radio func(Op) error
	self  func(Input) error // presses on this device itself

	// learning is held while LearnBells or Learn runs; asked is when Learn
	// may next ask each device which bond is its, and relearn runs it then.
	learning sync.Mutex
	asked    map[string]ask
	relearn  *time.Timer
	mu       sync.Mutex
	keys     held // on the linked device
	hand     hand // on the linked device
	// unlinks once nothing was pressed for idleLink
	idle *time.Timer

	// stopMu guards stopServing apart from mu, which a long press holds.
	stopMu      sync.Mutex
	stopServing context.CancelFunc // ends the control served now; nil when none is
}

// pairing is one device this device is the buddy of: bonded with it in
// their Bluetooth settings, and known by its doorbell's answer (Learn).
type pairing struct {
	Device string `gorm:"primaryKey"`
	// Platform is its platform when paired, for when it tells none: an iPhone
	// whose xenon iOS paused still needs the pointer, not a finger.
	Platform network.Platform
	// Stopped is whether its person stopped this keyboard there, as last
	// heard, for while its paused xenon tells nothing.
	Stopped bool
}

// stop is a keyboard this device's person stopped, kept until they allow it
// again.
type stop struct {
	Device string `gorm:"primaryKey"`
}

// NewBuddy is node's buddy, remembering in <dir>/control.db whom it is paired
// with. radio has the app's Bluetooth do an op and self has the app press on
// this device, each returning when it is done.
func NewBuddy(node *network.Node, dir string, radio func(Op) error, self func(Input) error) (*Buddy, error) {
	db, err := sqlite.Open(filepath.Join(dir, "control.db"))
	if err != nil {
		return nil, err
	}
	if err := db.AutoMigrate(&pairing{}, &bell{}, &stop{}); err != nil {
		return nil, err
	}
	b := &Buddy{node: node, db: db, radio: radio, self: self, asked: map[string]ask{}}
	b.relearn = time.AfterFunc(askAtMost, b.learnAgain)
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
		return b.finish(linked)
	}
	if b.stoppedOn(target) {
		return &words.Word{Key: "bluetooth.stopped_on", Args: words.Args{"device": target}}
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
			_ = b.finish(target)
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
	b.unlinkOthers(target)
	touch := b.node.StateOf(b.node.Name).Touch
	if err := b.radio(Op{Do: "link", Device: target, Descriptor: descriptor(touch)}); err != nil {
		if w := words.Of(err.Error()); w != nil && w.Key == "bluetooth.forgotten" {
			_ = b.unpaired(target) // Learn finds the bond again once it is made again
		}
		return err
	}
	b.keys, b.hand = held{}, handOn(touch, b.platformOf(target))
	b.node.SetState(func(s *network.State) { s.LinkedTo = target })
	return b.send(target, stroke{cleared, keyPause, linkRest})
}

// unlinkOthers has every other keyboard linked to target let go of it, as
// a target takes one keyboard link at a time; one someone presses through
// keeps it, and route never picks this one then.
func (b *Buddy) unlinkOthers(target string) {
	ctx, cancel := context.WithTimeout(context.Background(), raceWait)
	defer cancel()
	peers, _ := b.node.Peers(ctx)
	for _, p := range peers {
		if p.Online && p.State.LinkedTo == target && p.State.ControlledBy == "" {
			_ = b.node.Call(ctx, p.Name, "POST", unlinkPath+target, nil, nil)
		}
	}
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

// stoppedOn says whether target's person stopped this keyboard there: from
// its state while it tells one, else as last heard.
func (b *Buddy) stoppedOn(target string) bool {
	if b.node.Knows(target) {
		return slices.Contains(b.node.StateOf(target).StoppedFor, b.node.Name)
	}
	var p pairing
	b.db.Limit(1).Find(&p, "device = ?", target)
	return p.Stopped
}

func (b *Buddy) unlink(linked string) error {
	defer b.node.SetState(func(s *network.State) { s.LinkedTo = "" })
	sent := b.radio(Op{Do: "send", Device: linked, Reports: b.hand.released()})
	return errors.Join(sent, b.radio(Op{Do: "unlink", Device: linked}))
}

// finish unlinks linked, done with it, and shows the keyboard again for the
// next press or pairing.
func (b *Buddy) finish(linked string) error {
	defer b.Show()
	return b.unlink(linked)
}

// Show has the app's Bluetooth show the keyboard, for a device's person to
// pair with, and serve the doorbell, as far as this device can; neither
// asks the person anything, so a Bluetooth that is off fails quietly.
func (b *Buddy) Show() {
	if own := b.node.StateOf(b.node.Name); own.Buddy || own.Doorbell {
		_ = b.radio(Op{Do: "show", Descriptor: descriptor(own.Touch)})
	}
}

// send sends s's reports to target one at a time with its waits.
func (b *Buddy) send(target string, s stroke) error {
	for _, report := range s.reports {
		if err := b.radio(Op{Do: "send", Device: target, Reports: []Report{report}}); err != nil {
			return err
		}
		time.Sleep(s.pause)
	}
	time.Sleep(s.rest)
	return nil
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
	b.relearn.Stop()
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

// paired remembers this device is paired with device, of platform when known.
func (b *Buddy) paired(device string, platform network.Platform) error {
	if err := b.db.Save(&pairing{Device: device, Platform: platform}).Error; err != nil {
		return err
	}
	return b.publish()
}

// LearnPairings remembers what each paired peer tells: its platform, so a
// pairing made before platforms were kept learns it, and whether its person
// stopped this keyboard there.
func (b *Buddy) LearnPairings(peers []network.Peer) {
	for _, p := range peers {
		if p.State.Platform != "" {
			b.db.Model(&pairing{}).Where("device = ? AND platform <> ?", p.Name, p.State.Platform).Update("platform", p.State.Platform)
		}
		if b.node.Knows(p.Name) {
			stopped := slices.Contains(p.State.StoppedFor, b.node.Name)
			b.db.Model(&pairing{}).Where("device = ? AND stopped <> ?", p.Name, stopped).Update("stopped", stopped)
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

// publish tells the other devices whom this device is paired with and which
// keyboards its person stopped, each sorted and nil when none.
func (b *Buddy) publish() error {
	var buddyFor, stoppedFor []string
	if err := b.db.Model(&pairing{}).Order("device").Pluck("device", &buddyFor).Error; err != nil {
		return err
	}
	if err := b.db.Model(&stop{}).Order("device").Pluck("device", &stoppedFor).Error; err != nil {
		return err
	}
	b.node.SetState(func(s *network.State) {
		s.BuddyFor, s.StoppedFor = nilIfEmpty(buddyFor), nilIfEmpty(stoppedFor)
	})
	return nil
}

func nilIfEmpty(devices []string) []string {
	if len(devices) == 0 {
		return nil
	}
	return devices
}
