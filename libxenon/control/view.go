package control

import (
	"slices"
	"strings"

	"github.com/heyxenon/xenon/libxenon/network"
)

// View is a device's Control view: who presses on it and on whom it presses,
// one row per device, from everyone's state.
type View struct {
	Controlling []Row  `json:"controlling"` // its buddies, and ones it could have
	Controlled  []Row  `json:"controlled"`  // devices it is the buddy of, and ones it could be
	Hint        string `json:"hint"`        // e.g. "Pair at least one.", or ""
}

// Row is one device in a View.
type Row struct {
	Device string `json:"device"`
	Online bool   `json:"online"`
	Paired bool   `json:"paired"` // else it can be paired
	Busy   string `json:"busy"`   // the device controlling through this pairing now, or ""
}

// ViewOf is me's View, from my own state and my peers'. Only a device that
// can't press on itself now is offered buddies, each one that can be its
// keyboard; an offline peer tells nothing, so only my own pairings with it
// still show.
func ViewOf(me string, own network.State, peers []network.Peer) View {
	var v View
	online := map[string]bool{}
	for _, p := range peers {
		online[p.Name] = p.Online
		s := p.State
		switch {
		case slices.Contains(s.BuddyFor, me):
			busy := ""
			if s.LinkedTo == me {
				busy = s.ControlledBy
			}
			v.Controlling = append(v.Controlling, Row{Device: p.Name, Online: p.Online, Paired: true, Busy: busy})
		case p.Online && offered(s, own):
			v.Controlling = append(v.Controlling, Row{Device: p.Name, Online: true})
		}
		if p.Online && offered(own, s) && !slices.Contains(own.BuddyFor, p.Name) {
			v.Controlled = append(v.Controlled, Row{Device: p.Name, Online: true})
		}
	}
	for _, target := range own.BuddyFor {
		busy := ""
		if own.LinkedTo == target {
			busy = own.ControlledBy
		}
		v.Controlled = append(v.Controlled, Row{Device: target, Online: online[target], Paired: true, Busy: busy})
	}
	slices.SortFunc(v.Controlled, func(a, b Row) int { return strings.Compare(a.Device, b.Device) })
	switch {
	case needsBuddy(own.Platform) && !slices.ContainsFunc(v.Controlling, func(r Row) bool { return r.Paired }):
		v.Hint = "Pair at least one."
	case own.Platform == network.MacOS && slices.ContainsFunc(peers, func(p network.Peer) bool { return needsBuddy(p.State.Platform) }):
		v.Hint = macNoKeyboard
	}
	return v
}

// macNoKeyboard is why a Mac is no iPhone's keyboard: macOS takes no keyboard
// class of device, so an iPhone pairs with it as a computer and refuses its
// keyboard, and CoreBluetooth refuses to serve the HID service (0x1812).
const macNoKeyboard = "A Mac can't be an iPhone's keyboard. A Linux computer or an Android phone can."

// needsBuddy says whether a device on platform can't press on itself, so
// others reach it only through a buddy.
func needsBuddy(platform network.Platform) bool {
	return platform == network.IOS || platform == network.IPadOS
}

// offered says whether target is offered buddy as its keyboard.
func offered(buddy, target network.State) bool {
	return buddy.Buddy && !target.Presses && canBeKeyboard(buddy.Platform, target.Platform)
}

// canBeKeyboard says whether a buddy on platform buddy can be the Bluetooth
// keyboard of a device on platform target: a phone, tablet or Linux or
// Windows computer, but no iPhone or iPad for Windows, which keeps an app's
// Bluetooth LE keyboard nameless while they list only named ones.
func canBeKeyboard(buddy, target network.Platform) bool {
	switch target {
	case network.IOS, network.IPadOS:
		return buddy != network.Windows
	case network.Android, network.Linux, network.Windows:
		return true
	}
	return false
}
