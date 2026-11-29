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

// ViewOf is me's View, from my own state and my peers'. Only an iPhone or
// iPad needs a buddy, and only it is offered one; an offline peer tells
// nothing, so only my own pairings with it still show.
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
		case p.Online && s.Buddy && needsBuddy(own.Platform):
			v.Controlling = append(v.Controlling, Row{Device: p.Name, Online: true})
		}
		if p.Online && own.Buddy && needsBuddy(s.Platform) && !slices.Contains(own.BuddyFor, p.Name) {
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
