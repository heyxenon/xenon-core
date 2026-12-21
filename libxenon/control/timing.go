package control

import "time"

// The waits control is tuned by. The Bluetooth pauses in hid.go are measured
// on real devices and stay there.
const (
	// pingEvery and pingWait: both ends of a control socket ping each other,
	// so a device that dropped off is let go of within about 15 s. tsnet alone
	// notices only after about two hours, and a buddy would hold keys down
	// that long.
	pingEvery = 5 * time.Second
	pingWait  = 10 * time.Second

	// raceWait is how long a controller waits for a device to answer: a Mac
	// or desktop buddy waits up to 30 s for its Bluetooth link, so wait longer.
	raceWait = 40 * time.Second
)

// idleLink is how long a controller may press nothing before the link drops,
// so the target has its own keyboard back; the next press links again. A test
// shortens it.
var idleLink = 2 * time.Minute
