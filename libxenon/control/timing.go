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

	// consentWait is how long a target waits for its person to allow
	// control: long enough to notice the question and answer it.
	consentWait = 30 * time.Second

	// raceWait is how long a controller waits for a device to answer: a
	// Bluetooth link takes up to about 11 s, and a target waits up to
	// consentWait for its person.
	raceWait = consentWait + 10*time.Second

	// pairWait is how long a device waits for another to pair with it or
	// forget it: pairing waits for people on both devices.
	pairWait = 3 * time.Minute
)

// idleLink is how long a controller may press nothing before the link drops,
// so the target has its own keyboard back; the next press links again. A test
// shortens it.
var idleLink = 2 * time.Minute
