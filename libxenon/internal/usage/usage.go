// Package usage counts how xenon is used, anonymously, and only while the
// person has switched sharing on. See README.md for exactly what is sent.
package usage

import (
	"bytes"
	"encoding/json"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// secret is the measurement API secret, set at build time with
// -ldflags "-X .../internal/usage.secret=…". Without it nothing is sent.
var secret string

// Config is xenon.jsonc's "usage": where the counts go.
type Config struct {
	URL           string `json:"url"`
	MeasurementID string `json:"measurementId"`
}

// Device is what the counts say about this device, and no more.
type Device struct {
	Platform string // e.g. "android"
	Kind     string // e.g. "phone"
	Version  string // the app's version
	Language string // the person's language tag, e.g. "en-IN"
}

// Options starts a Usage.
type Options struct {
	Config
	Device
	File   string // where the client id and the setting are kept
	Source string // how the app was installed, e.g. "sideload"
}

// kept is what lives in the file.
type kept struct {
	Client  string `json:"client"`  // random, made when sharing turns on and dropped when it turns off; ties counts together
	Version string `json:"version"` // the version that last opened with sharing on
	Day     string `json:"day"`     // the last day a daily snapshot was counted
	Share   bool   `json:"share"`
}

// Usage counts events while sharing is on.
type Usage struct {
	opts    Options
	session int64
	send    func(address string, body []byte)

	mu   sync.Mutex
	kept kept
}

// Open reads what was kept and counts the app opening if sharing is on.
func Open(o Options) *Usage {
	u := &Usage{opts: o, session: time.Now().Unix(), send: post}
	u.kept = u.read()
	was := u.kept.Version
	if u.kept.Share {
		u.kept.Version = o.Version
	}
	u.save()
	if u.kept.Share {
		u.countOpened(was)
	}
	return u
}

func (u *Usage) countOpened(was string) {
	switch was {
	case "":
		u.Count("first_opened", map[string]any{"install_source": u.opts.Source})
	case u.opts.Version:
	default:
		u.Count("update_installed", nil)
	}
	u.Count("opened", nil)
}

// Sharing says whether counts are sent.
func (u *Usage) Sharing() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.kept.Share
}

// Share turns sending on or off, and keeps the choice.
func (u *Usage) Share(on bool) {
	u.mu.Lock()
	switch {
	case on && !u.kept.Share:
		u.kept.Client = uuid.NewString() // new each time, so counts from before cannot be tied to the new ones
	case !on:
		u.kept.Client = ""
	}
	u.kept.Share = on && Offered
	u.save()
	u.mu.Unlock()
}

// Daily says whether the day's snapshot is still to be counted, and marks it counted.
func (u *Usage) Daily(at time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	today := at.UTC().Format(time.DateOnly)
	if !u.kept.Share || u.kept.Day == today {
		return false
	}
	u.kept.Day = today
	u.save()
	return true
}

// Platform is this device's platform, for counts about the device that thinks.
func (u *Usage) Platform() string { return u.opts.Platform }

// Kind is this device's kind.
func (u *Usage) Kind() string { return u.opts.Kind }

// Count sends one event with params, which hold only numbers and words from a fixed list.
func (u *Usage) Count(name string, params map[string]any) {
	u.mu.Lock()
	sharing, id := u.kept.Share, u.kept.Client
	u.mu.Unlock()
	if !sharing || !Offered || secret == "" || u.opts.MeasurementID == "" {
		return
	}
	d := u.opts.Device
	all := map[string]any{"platform": d.Platform, "app_version": d.Version, "device_kind": d.Kind, "session_id": u.session, "engagement_time_msec": 1}
	maps.Copy(all, params)
	body := map[string]any{
		"client_id": id,
		"device":    map[string]string{"operating_system": d.Platform, "language": d.Language},
		"events":    []any{map[string]any{"name": name, "params": all}},
		"user_properties": map[string]any{
			"platform":    map[string]string{"value": d.Platform},
			"app_version": map[string]string{"value": d.Version},
		},
	}
	if country := countryOf(d.Language); country != "" {
		body["user_location"] = map[string]string{"country_id": country}
	}
	sent, _ := json.Marshal(body)
	address := u.opts.URL + "?" + url.Values{"measurement_id": {u.opts.MeasurementID}, "api_secret": {secret}}.Encode()
	go u.send(address, sent)
}

// countryOf is the region of a language tag such as "en-IN", or "".
func countryOf(tag string) string {
	parts := strings.FieldsFunc(tag, func(r rune) bool { return r == '-' || r == '_' })
	for _, p := range parts[min(1, len(parts)):] {
		if len(p) == 2 && p == strings.ToUpper(p) {
			return p
		}
	}
	return ""
}

var client = &http.Client{Timeout: 10 * time.Second}

func post(address string, body []byte) {
	if answer, err := client.Post(address, "application/json", bytes.NewReader(body)); err == nil {
		answer.Body.Close()
	}
}

func (u *Usage) read() kept {
	var k kept
	if data, err := os.ReadFile(u.opts.File); err == nil {
		_ = json.Unmarshal(data, &k) // a damaged file starts over
	}
	return k
}

// save keeps the file; the caller holds the lock, or is Open.
func (u *Usage) save() {
	data, err := json.Marshal(u.kept)
	if err != nil {
		log.Printf("usage: keeping what was counted: %v", err)
		return
	}
	if err := os.WriteFile(u.opts.File, data, 0o600); err != nil {
		log.Printf("usage: keeping what was counted: %v", err)
	}
}
