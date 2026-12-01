package control

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/heyxenon/xenon/libxenon/network"
)

// Report is one Bluetooth keyboard, mouse or touch message for the app to send, e.g.
// {"id":1,"data":"AAAEAAAAAAA="} holds down A.
type Report struct {
	ID   uint8  `json:"id"`
	Data []byte `json:"data"`
}

const (
	keyboardID = 1 // 8 bytes: modifier bits, 0, up to six keys held
	mouseID    = 2 // 4 bytes: button bits, x, y and wheel moves of -127..127
	mediaID    = 3 // 2 bytes: one media key, little-endian, e.g. Home 0x223
	touchID    = 4 // 5 bytes: finger-down bits, x and y of 0..32767, little-endian
	pointerID  = 5 // 6 bytes: button bits, x and y of 0..32767, little-endian, wheel move
)

// descriptor is what this device says it is when it pairs: a keyboard, a
// mouse and media keys, and with touch also a touchscreen and an absolute
// pointer. Changing it means pairing again.
func descriptor(touch bool) []byte {
	if !touch {
		return slices.Clone(keyboardMouse)
	}
	return slices.Concat(keyboardMouse, touchscreen, pointer)
}

var keyboardMouse = []byte{
	0x05, 0x01, 0x09, 0x06, 0xa1, 0x01, 0x85, keyboardID,
	0x05, 0x07, 0x19, 0xe0, 0x29, 0xe7, 0x15, 0x00, 0x25, 0x01, 0x75, 0x01, 0x95, 0x08, 0x81, 0x02,
	0x95, 0x01, 0x75, 0x08, 0x81, 0x01,
	0x95, 0x06, 0x75, 0x08, 0x15, 0x00, 0x25, 0x65, 0x05, 0x07, 0x19, 0x00, 0x29, 0x65, 0x81, 0x00,
	0xc0,
	0x05, 0x01, 0x09, 0x02, 0xa1, 0x01, 0x85, mouseID, 0x09, 0x01, 0xa1, 0x00,
	0x05, 0x09, 0x19, 0x01, 0x29, 0x03, 0x15, 0x00, 0x25, 0x01, 0x95, 0x03, 0x75, 0x01, 0x81, 0x02,
	0x95, 0x01, 0x75, 0x05, 0x81, 0x01,
	0x05, 0x01, 0x09, 0x30, 0x09, 0x31, 0x09, 0x38, 0x15, 0x81, 0x25, 0x7f, 0x75, 0x08, 0x95, 0x03, 0x81, 0x06,
	0xc0, 0xc0,
	0x05, 0x0c, 0x09, 0x01, 0xa1, 0x01, 0x85, mediaID,
	0x15, 0x00, 0x26, 0xff, 0x03, 0x19, 0x00, 0x2a, 0xff, 0x03, 0x75, 0x10, 0x95, 0x01, 0x81, 0x00,
	0xc0,
}

var touchscreen = []byte{
	0x05, 0x0d, 0x09, 0x02, 0xa1, 0x01, 0x85, touchID, 0x09, 0x20, 0xa1, 0x00,
	0x09, 0x42, 0x09, 0x32, 0x15, 0x00, 0x25, 0x01, 0x75, 0x01, 0x95, 0x02, 0x81, 0x02,
	0x95, 0x06, 0x81, 0x03,
	0x05, 0x01, 0x09, 0x30, 0x09, 0x31, 0x15, 0x00, 0x26, 0xff, 0x7f, 0x75, 0x10, 0x95, 0x02, 0x81, 0x02,
	0xc0, 0xc0,
}

var pointer = []byte{
	0x05, 0x01, 0x09, 0x02, 0xa1, 0x01, 0x85, pointerID, 0x09, 0x01, 0xa1, 0x00,
	0x05, 0x09, 0x19, 0x01, 0x29, 0x03, 0x15, 0x00, 0x25, 0x01, 0x95, 0x03, 0x75, 0x01, 0x81, 0x02,
	0x95, 0x01, 0x75, 0x05, 0x81, 0x01,
	0x05, 0x01, 0x09, 0x30, 0x09, 0x31, 0x15, 0x00, 0x26, 0xff, 0x7f, 0x75, 0x10, 0x95, 0x02, 0x81, 0x02,
	0x09, 0x38, 0x15, 0x81, 0x25, 0x7f, 0x75, 0x08, 0x95, 0x01, 0x81, 0x06,
	0xc0, 0xc0,
}

// The waits targets were measured to keep up with.
const (
	keyPause  = 15 * time.Millisecond  // after each key report
	linkRest  = time.Second            // after connecting, before the first key
	movePause = 8 * time.Millisecond   // after each mouse step
	parkPause = 2 * time.Millisecond   // after each step to the corner
	parkRest  = 200 * time.Millisecond // once in the corner
	tapPause  = 80 * time.Millisecond  // after each absolute pointer report
)

// What each key types on a US keyboard, from key number 4 on, without and
// with Shift; 0 where it types nothing.
const (
	firstKey = 4
	plain    = "abcdefghijklmnopqrstuvwxyz1234567890\n\x1b\b\t -=[]\\\x00;'`,./"
	shifted  = "ABCDEFGHIJKLMNOPQRSTUVWXYZ!@#$%^&*()\x00\x00\x00\x00\x00_+{}|\x00:\"~<>?"
	shiftBit = 0x02 // left Shift in a keyboard report's modifier bits
)

// keyNumbers are the keyboard keys Key names that aren't a letter or a
// digit.
var keyNumbers = map[string]uint16{
	"enter": 40, "escape": 41, "backspace": 42, "tab": 43, "space": 44,
	"f1": 58, "f2": 59, "f3": 60, "f4": 61, "f5": 62, "f6": 63,
	"f7": 64, "f8": 65, "f9": 66, "f10": 67, "f11": 68, "f12": 69,
	"right": 79, "left": 80, "down": 81, "up": 82,
	"ctrl": 0xe0, "shift": 0xe1, "alt": 0xe2, "cmd": 0xe3, // modifiers
}

// mediaKeys are the keys Key names that go as a media key.
var mediaKeys = map[string]uint16{
	"home": 0x223, "back": 0x224, "volumeUp": 0xe9, "volumeDown": 0xea,
	"globe": 0x29d, // the Fn key of Apple keyboards; Globe+N opens Notification Center
}

// cleared lets go of every key, mouse button and media key.
var cleared = []Report{{keyboardID, make([]byte, 8)}, {mouseID, make([]byte, 4)}, {mediaID, make([]byte, 2)}}

// typed is the reports that type text, each key pressed and let go; an
// error if a US keyboard can't type one of its characters.
func typed(text string) ([]Report, error) {
	var reports []Report
	for _, r := range text {
		p, s := strings.IndexRune(plain, r), strings.IndexRune(shifted, r)
		switch {
		case r != 0 && p >= 0:
			reports = append(reports, pressed(0, byte(firstKey+p))...)
		case r != 0 && s >= 0:
			reports = append(reports, pressed(shiftBit, byte(firstKey+s))...)
		default:
			return nil, fmt.Errorf("can't type “%c”", r)
		}
	}
	return reports, nil
}

// pressed presses key with mods held around it, then lets go of all.
func pressed(mods, key byte) []Report {
	down, up := Report{keyboardID, []byte{mods, 0, key, 0, 0, 0, 0, 0}}, Report{keyboardID, make([]byte, 8)}
	if mods == 0 {
		return []Report{down, up}
	}
	modsOnly := Report{keyboardID, []byte{mods, 0, 0, 0, 0, 0, 0, 0}}
	return []Report{modsOnly, down, modsOnly, up}
}

// held is what a controller holds down on the keyboard now.
type held struct {
	mods byte   // a bit per modifier
	keys []byte // at most six
}

// key presses or lets go of k and answers the report that says what is held
// now; a media key goes as one instead.
func (h *held) key(k Key) ([]Report, error) {
	if n, ok := mediaKeys[k.Name]; ok {
		if !k.Down {
			n = 0
		}
		return []Report{{mediaID, []byte{byte(n), byte(n >> 8)}}}, nil
	}
	n, ok := keyNumbers[k.Name]
	if len(k.Name) == 1 {
		if i := strings.Index(plain[:36], k.Name); i >= 0 { // a to z, then 1 to 9 and 0
			n, ok = uint16(firstKey+i), true
		}
	}
	switch {
	case !ok:
		return nil, fmt.Errorf("no key named %q", k.Name)
	case n >= 0xe0 && k.Down:
		h.mods |= 1 << (n - 0xe0)
	case n >= 0xe0:
		h.mods &^= 1 << (n - 0xe0)
	case k.Down && !slices.Contains(h.keys, byte(n)) && len(h.keys) < 6:
		h.keys = append(h.keys, byte(n))
	case !k.Down:
		h.keys = slices.DeleteFunc(h.keys, func(b byte) bool { return b == byte(n) })
	}
	data := make([]byte, 8)
	data[0] = h.mods
	copy(data[2:], h.keys)
	return []Report{{keyboardID, data}}, nil
}

const (
	touchMax  = 32767      // the far edge for the touchscreen and absolute pointer
	most      = 127        // the farthest one mouse report moves or turns the wheel
	moveStep  = 20         // the farthest one step of a mouse move goes
	glideStep = 256        // the farthest one step of a held absolute pointer goes
	parkUnits = -most * 50 // from anywhere on the screen to its top-left corner
	notch     = 40         // the wheel pixels a controller sends for one notch
)

// stroke is reports sent one at a time, each followed by pause, then a rest.
type stroke struct {
	reports     []Report
	pause, rest time.Duration
}

// hand is how a pointer presses on the target, chosen when pairing: a finger
// on its touchscreen, its absolute pointer (AssistiveTouch on an iPhone or
// iPad), or a mouse moved from the top-left corner, span units across.
type hand struct {
	touch, point bool
	span         [2]float64
	parked       bool
	at           [2]int // 0..touchMax, or mouse units from the corner
	buttons      byte   // the mouse's held now
	down         byte   // the finger's or the absolute pointer's held now
	wheel        int    // pixels short of a notch
}

// handOn is the hand for a target on platform, paired with touch or not.
func handOn(touch bool, platform network.Platform) hand {
	iPhone := platform == network.IOS || platform == network.IPadOS
	span := [2]float64{302, 537} // measured on an iPhone
	if platform == network.Android {
		span = [2]float64{352, 764} // measured on an Android phone
	}
	return hand{touch: touch && !iPhone, point: touch && iPhone, span: span}
}

// pointed is the strokes that put the pointer at x, y (0..1 of the screen)
// with buttons held: 1 left, 2 right, 4 middle. A finger down is left held.
func (h *hand) pointed(x, y float64, buttons byte) []stroke {
	switch {
	case h.point:
		at := [2]int{edge(x), edge(y)}
		if at == h.at && buttons == h.down {
			return nil // an iPhone scrolls only by wheel turns close together, so nothing goes between them
		}
		strokes := []stroke{{[]Report{pointAt(at, 0)}, tapPause, 0}}
		if h.down != 0 {
			// A held pointer that jumps doesn't drag as a finger does, so it glides there.
			strokes = []stroke{{glided(h.at, at, h.down), movePause, 0}}
		}
		if buttons != h.down {
			// An iPhone presses and lets go where the pointer already is, so it moves there first.
			pause := tapPause
			if buttons != 0 {
				pause = movePause // a press that rests before it moves doesn't drag
			}
			strokes = append(strokes, stroke{[]Report{pointAt(at, buttons)}, pause, 0})
		}
		h.at, h.down = at, buttons
		return strokes
	case h.touch:
		if buttons == 0 && h.down == 0 {
			return nil // hovering: a touchscreen has nothing to show
		}
		h.at, h.down = [2]int{edge(x), edge(y)}, buttons
		return []stroke{{[]Report{touchAt(h.at, buttons != 0)}, 0, 0}}
	}
	var strokes []stroke
	if !h.parked || buttons != 0 && h.buttons == 0 {
		// A mouse can't tell where it is, so it starts again from the corner.
		strokes = append(strokes, stroke{moved(parkUnits, parkUnits, 0, most), parkPause, parkRest})
		h.at, h.parked = [2]int{}, true
	}
	to := [2]int{int(math.Round(x * h.span[0])), int(math.Round(y * h.span[1]))}
	strokes = append(strokes, stroke{moved(to[0]-h.at[0], to[1]-h.at[1], h.buttons, moveStep), movePause, 0})
	h.at = to
	if buttons != h.buttons {
		h.buttons = buttons
		strokes = append(strokes, stroke{[]Report{{mouseID, []byte{buttons, 0, 0, 0}}}, 0, 0})
	}
	return strokes
}

// wheeled is the strokes that turn the wheel by pixels: more than 0 turns
// it away from you, which scrolls up.
func (h *hand) wheeled(pixels int) []stroke {
	h.wheel += pixels
	notches := h.wheel / notch
	h.wheel %= notch
	var reports []Report
	for notches != 0 {
		n := min(max(notches, -most), most)
		reports = append(reports, h.turned(n))
		notches -= n
	}
	return []stroke{{reports, movePause, 0}}
}

// turned is the wheel turned by n notches, more than 0 away from you.
func (h *hand) turned(n int) Report {
	if !h.point {
		return Report{mouseID, []byte{h.buttons, 0, 0, byte(int8(n))}}
	}
	// An iPhone scrolls only by the wheel of the pointer it shows, and the
	// content follows the wheel as it follows a finger.
	r := pointAt(h.at, h.down)
	r.Data[5] = byte(int8(-n))
	return r
}

// released lets go of every key, button and finger.
func (h *hand) released() []Report {
	switch {
	case h.down != 0 && h.touch:
		return slices.Concat(cleared, []Report{touchAt(h.at, false)})
	case h.down != 0 && h.point:
		return slices.Concat(cleared, []Report{pointAt(h.at, 0)})
	}
	return cleared
}

// edge is v of 0..1 as 0..touchMax.
func edge(v float64) int { return int(math.Round(v * touchMax)) }

// touchAt is the finger at at, down or lifted.
func touchAt(at [2]int, down bool) Report {
	var bits byte
	if down {
		bits = 0x03 // touching and in range
	}
	return Report{touchID, []byte{bits, byte(at[0]), byte(at[0] >> 8), byte(at[1]), byte(at[1] >> 8)}}
}

// pointAt is the absolute pointer at at with buttons held, its wheel still.
func pointAt(at [2]int, buttons byte) Report {
	return Report{pointerID, []byte{buttons, byte(at[0]), byte(at[0] >> 8), byte(at[1]), byte(at[1] >> 8), 0}}
}

// glided is the absolute pointer moved from, to with buttons held, in even
// steps of at most glideStep.
func glided(from, to [2]int, buttons byte) []Report {
	n := (max(abs(to[0]-from[0]), abs(to[1]-from[1])) + glideStep - 1) / glideStep
	reports := make([]Report, n)
	for i := range reports {
		reports[i] = pointAt([2]int{from[0] + (to[0]-from[0])*(i+1)/n, from[1] + (to[1]-from[1])*(i+1)/n}, buttons)
	}
	return reports
}

// moved is the mouse moved by dx, dy with buttons held, in even steps of at
// most step each way.
func moved(dx, dy int, buttons byte, step int) []Report {
	n := (max(abs(dx), abs(dy)) + step - 1) / step
	reports := make([]Report, n)
	for i := range reports {
		x, y := part(dx, n, i), part(dy, n, i)
		reports[i] = Report{mouseID, []byte{buttons, byte(int8(x)), byte(int8(y)), 0}}
	}
	return reports
}

// part is the i-th of n whole parts of total that differ by at most one.
func part(total, n, i int) int {
	p := abs(total) / n
	if i < abs(total)%n {
		p++
	}
	if total < 0 {
		return -p
	}
	return p
}

func abs(v int) int { return max(v, -v) }
