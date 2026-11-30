package plugins

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/adhocore/gronx"
)

// soonest is how often a schedule may run at most, so the battery lasts.
const soonest = 15 * time.Minute

// states are the events an app may hear, each with the states it has;
// a notice has none.
var states = map[string][]string{
	"notice":    nil,
	"power":     {"plugged", "unplugged", "low"},
	"screen":    {"locked", "unlocked"},
	"place":     {"enter", "exit"},
	"bluetooth": {"connected", "gone"},
	"focus":     {"on", "off"},
}

// When is what sets a plugin off: a schedule, At, or what it is On.
type When struct {
	At     string   `json:"at,omitempty"`     // a cron line in the device's time
	On     string   `json:"on,omitempty"`     // "run", or an event the app hears, such as "notice"
	State  string   `json:"state,omitempty"`  // the event's state, such as "locked"
	Words  []string `json:"words,omitempty"`  // a notice: the words it must say, all of them
	Name   string   `json:"name,omitempty"`   // bluetooth: words the device's name has
	Lat    float64  `json:"lat,omitempty"`    // place: the circle's middle and size
	Lon    float64  `json:"lon,omitempty"`    //
	Metres float64  `json:"metres,omitempty"` //
}

// hears reports whether e sets w off: an event of its kind and state that
// says all its words. A schedule hears no event, even one without a kind.
func (w When) hears(e Event) bool {
	return w.On != "" && e.kind() == w.On && (w.State == "" || w.State == e.text("state")) &&
		saysAll(e.said(), w.Words) && saysAll(e.text("name"), wordsOf(w.Name))
}

// saysAll reports whether text has each of words, in any case.
func saysAll(text string, words []string) bool {
	said := wordsOf(text)
	for _, word := range words {
		if !slices.Contains(said, strings.ToLower(word)) {
			return false
		}
	}
	return true
}

// wordsOf is text's words in lower case, without punctuation.
func wordsOf(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}

// checkWhen says what is wrong with w, in words the model can fix: it
// names a schedule whose runs in the next day are soonest apart, run, or an
// event this device hears.
func checkWhen(w When, now time.Time, hears []string) error {
	wanted, isEvent := states[w.On]
	switch {
	case (w.At == "") == (w.On == ""):
		return errors.New(`when has at, a cron line such as {"at":"0 8 * * 1-5"}, or on, such as {"on":"notice","words":["parcel"]}.`)
	case w.At != "":
		return checkSoonest(w.At, now)
	case w.On == "run":
		return nil
	case !isEvent || !slices.Contains(hears, w.On):
		return fmt.Errorf("This device can't hear %q; besides at and run, it hears %s.", w.On, orNothing(hears))
	case wanted != nil && !slices.Contains(wanted, w.State):
		return fmt.Errorf("%s has the state %s.", w.On, strings.Join(wanted, ", "))
	case w.On == "place" && (w.Lat < -90 || w.Lat > 90 || w.Lon < -180 || w.Lon > 180 || w.Metres < 100 || w.Metres > 10000):
		return errors.New("A place has lat, lon and metres, from 100 to 10000.")
	}
	return nil
}

func orNothing(hears []string) string {
	if len(hears) == 0 {
		return "nothing more"
	}
	return strings.Join(hears, ", ")
}

func checkSoonest(at string, now time.Time) error {
	if !gronx.IsValid(at) {
		return fmt.Errorf("at is a cron line, such as \"0 8 * * 1-5\", not %q.", at)
	}
	next, err := gronx.NextTickAfter(at, now, false)
	if err != nil {
		return fmt.Errorf("at never comes: %v.", err)
	}
	for next.Before(now.Add(24 * time.Hour)) {
		after, err := gronx.NextTickAfter(at, next, false)
		if err != nil {
			return nil
		}
		if after.Sub(next) < soonest {
			return errors.New("at runs at most every 15 minutes, so the battery lasts.")
		}
		next = after
	}
	return nil
}
