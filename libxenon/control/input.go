// Package control is how one device presses on another: the input a
// controller sends, and this device as a Bluetooth keyboard and mouse for
// devices that can't press on themselves.
package control

// Input is one thing a controller does; exactly one field is set, e.g.
// {"text":"hi"} or {"touch":{"x":0.5,"y":0.25,"down":true}}.
type Input struct {
	Text    string `json:"text,omitempty"` // typed as it is
	Key     *Key   `json:"key,omitempty"`
	Mouse   *Mouse `json:"mouse,omitempty"`
	Touch   *Touch `json:"touch,omitempty"`
	Release bool   `json:"release,omitempty"` // let go of everything: control ended
}

// Key is one key pressed or let go, e.g. {"name":"enter","down":true}.
// Names: a to z, 0 to 9, f1 to f12, enter, escape, backspace, tab, space,
// up, down, left, right, shift, ctrl, alt and cmd; home goes to the home
// screen, back goes back, recents shows the recent apps, and volumeUp and
// volumeDown turn the sound up and down. Over Bluetooth there is no recents.
type Key struct {
	Name string `json:"name"`
	Down bool   `json:"down"` // true pressed, false let go
}

// Mouse is where the mouse is now and what it holds.
type Mouse struct {
	X       float64 `json:"x"`       // 0..1 across the target's screen
	Y       float64 `json:"y"`       // 0..1 down it
	Buttons uint8   `json:"buttons"` // held: 1 left, 2 right, 4 middle
	Wheel   int     `json:"wheel"`   // pixels scrolled since the last one; more than 0 scrolls up
}

// Touch is one finger on the target's screen. Several fingers may be down at
// once on a target that presses on itself, each with its own Finger; over
// Bluetooth only finger 0 presses.
type Touch struct {
	Finger uint8   `json:"finger"` // which one, from 0
	X      float64 `json:"x"`      // 0..1 across
	Y      float64 `json:"y"`      // 0..1 down
	Down   bool    `json:"down"`   // false once it lifts
}
