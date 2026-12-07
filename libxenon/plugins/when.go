package plugins

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/adhocore/gronx"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

const (
	soonest      = 15 * time.Minute // how often a schedule may run at most, so the battery lasts
	mostTriggers = 4
)

// states are the events that set plugins off, each with the states it has;
// a notice has none.
var states = map[string][]string{
	"notice":         nil,
	"notice_removed": nil,
	"power":          {"plugged", "unplugged", "low", "okay"},
	"motion":         nil,
	"screen":         {"locked", "unlocked"},
	"place":          {"enter", "exit"},
	"bluetooth":      {"connected", "gone"},
	"focus":          {"on", "off"},
	"presence":       {"came", "went"},
}

// always are the triggers every device has besides at, which Go hears
// itself, with no app to hear them.
var always = []string{"run", "reply", "signal", "presence"}

// Hearable is the triggers a device has besides at: those every device has,
// and the events its app hears.
func Hearable(hears []string) []string {
	return slices.Concat(always, hears)
}

// Trigger is one thing that sets a plugin off: a schedule, At, or what it
// is On.
type Trigger struct {
	At     string   `json:"at,omitempty"`     // a cron line in the device's time
	On     string   `json:"on,omitempty"`     // "run", "reply", or an event the app hears, such as "notice"
	State  string   `json:"state,omitempty"`  // the event's state, such as "locked"
	Words  []string `json:"words,omitempty"`  // a notice: the words or phrases it must say, all of them
	App    string   `json:"app,omitempty"`    // a notice: words the app's name has
	From   string   `json:"from,omitempty"`   // a notice: words its sender's name has
	Name   string   `json:"name,omitempty"`   // words the name has: the Bluetooth device's, the signal's or the device's that came or went
	Lat    float64  `json:"lat,omitempty"`    // place: the circle's middle and size
	Lon    float64  `json:"lon,omitempty"`    //
	Metres float64  `json:"metres,omitempty"` //
	Below  float64  `json:"below,omitempty"`  // power low: the battery's percent it falls to, low unless it says
}

// hears reports whether e sets t off: an event of its kind and state, from
// the app and sender it names, saying all its words. A schedule hears no
// event, even one without a kind.
func (t Trigger) hears(e Event) bool {
	return t.On != "" && e.kind() == t.On && (t.State == "" || t.State == e.text("state")) &&
		has(e.words(), t.Words) && hasWords(e.text("app"), t.App) && hasWords(e.sender(), t.From) && hasWords(e.text("name"), t.Name) && t.fellTo(e)
}

// fellTo reports whether e, when it is the battery falling, falls past t's
// line: Below, or else low. Every other event passes.
func (t Trigger) fellTo(e Event) bool {
	if e.kind() != "power" || e.text("state") != "low" {
		return true
	}
	line := cmp.Or(t.Below, low)
	was, _ := e["was"].(float64)
	percent, _ := e["percent"].(float64)
	return was > line && percent <= line
}

// has reports whether text has each of phrases, its words side by side, in
// any case and with or without accents; an empty phrase is in every text.
func has(text string, phrases []string) bool {
	said := " " + strings.Join(wordsOf(text), " ") + " "
	for _, phrase := range phrases {
		words := wordsOf(phrase)
		if len(words) > 0 && !strings.Contains(said, " "+strings.Join(words, " ")+" ") {
			return false
		}
	}
	return true
}

// hasWords reports whether text has words side by side, as has does.
func hasWords(text, words string) bool {
	return has(text, []string{words})
}

// wordsOf is text's words in lower case, without punctuation or accents.
func wordsOf(text string) []string {
	plain, _, _ := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), text)
	return strings.FieldsFunc(strings.ToLower(plain), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}

// checkWhen says what is wrong with when, in words the model can fix.
func checkWhen(when []Trigger, now time.Time, hears []string) error {
	places := 0
	for _, t := range when {
		if t.On == "place" {
			places++
		}
	}
	switch {
	case len(when) == 0 || len(when) > mostTriggers:
		return fmt.Errorf(`when lists 1 to %d triggers, such as [{"at":"0 8 * * 1-5"}] or [{"on":"notice","words":["parcel"]}].`, mostTriggers)
	case places > 1:
		return errors.New("A plugin has one place at most.")
	}
	for _, t := range when {
		if err := checkTrigger(t, now, hears); err != nil {
			return err
		}
	}
	return nil
}

// checkTrigger names a schedule whose runs in the next day are soonest
// apart, a trigger every device has, or an event this device hears.
func checkTrigger(t Trigger, now time.Time, hears []string) error {
	wanted, isEvent := states[t.On]
	switch {
	case (t.At == "") == (t.On == ""):
		return errors.New(`A trigger has at, a cron line such as {"at":"0 8 * * 1-5"}, or on, such as {"on":"notice","words":["parcel"]}.`)
	case t.At != "":
		return checkSoonest(t.At, now)
	case t.On == "signal" && strings.TrimSpace(t.Name) == "":
		return errors.New(`A signal trigger names the signal, such as {"on":"signal","name":"leaving-home"}.`)
	case !slices.Contains(always, t.On) && (!isEvent || !slices.Contains(hears, t.On)):
		return fmt.Errorf("This device can't hear %q; besides at, %s, it hears %s.", t.On, strings.Join(always, ", "), orNothing(hears))
	case wanted != nil && !slices.Contains(wanted, t.State):
		return fmt.Errorf("%s has the state %s.", t.On, strings.Join(wanted, ", "))
	case t.Below != 0 && (t.On != "power" || t.State != "low" || t.Below < 1 || t.Below > 99):
		return errors.New(`below is a percent from 1 to 99, for {"on":"power","state":"low","below":20}.`)
	case t.On == "place" && (t.Lat < -90 || t.Lat > 90 || t.Lon < -180 || t.Lon > 180 || t.Metres < 100 || t.Metres > 10000):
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
