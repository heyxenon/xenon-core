package usage

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func opened(file, version string) (*Usage, chan string) {
	secret = "s"
	sent := make(chan string, 10)
	u := &Usage{opts: Options{Config: Config{URL: "http://x", MeasurementID: "G-1"}, Device: Device{Platform: "android", Kind: "phone", Version: version, Language: "en-IN"}, File: file}, send: func(_ string, body []byte) {
		sent <- string(body)
	}}
	return u, sent
}

func TestNothingIsSentWhileOff(t *testing.T) {
	u, sent := opened(filepath.Join(t.TempDir(), "usage.json"), "1")
	u.Count("opened", nil) // sends from a goroutine only when on, so an empty channel now is final
	if u.Daily(time.Now()) {
		t.Error("a snapshot is due while sharing is off")
	}
	if len(sent) != 0 {
		t.Error("sent while off")
	}
}

func TestSendsOnlyTheAnonymousFieldsWhenOn(t *testing.T) {
	u, sent := opened(filepath.Join(t.TempDir(), "usage.json"), "1")
	u.Share(true)
	u.Count("device_joined", map[string]any{"phones": 2})
	var body string
	select {
	case body = <-sent:
	case <-time.After(time.Second):
		t.Fatal("nothing sent while on")
	}
	for _, want := range []string{`"name":"device_joined"`, `"phones":2`, `"country_id":"IN"`, `"platform":"android"`} {
		if !strings.Contains(body, want) {
			t.Errorf("%s is missing from %s", want, body)
		}
	}
}

func TestDailyOncePerDay(t *testing.T) {
	u, _ := opened(filepath.Join(t.TempDir(), "usage.json"), "1")
	u.Share(true)
	day := time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)
	if !u.Daily(day) || u.Daily(day.Add(time.Hour)) || !u.Daily(day.Add(24*time.Hour)) {
		t.Error("the snapshot is not once a day")
	}
}

func TestOpenKeepsClientAndCountsFirstOpenThenUpdate(t *testing.T) {
	secret = "s"
	file := filepath.Join(t.TempDir(), "usage.json")
	first := Open(Options{Config: Config{MeasurementID: "G-1"}, Device: Device{Version: "1"}, File: file})
	first.Share(true)
	id := first.kept.Client
	second := Open(Options{Config: Config{MeasurementID: "G-1"}, Device: Device{Version: "1"}, File: file})
	if second.kept.Client != id || !second.Sharing() {
		t.Error("the client id or the choice was not kept")
	}
	if second.kept.Version != "1" {
		t.Errorf("version = %q, want 1", second.kept.Version)
	}
}

func TestClientIsNewEachTimeSharingTurnsOn(t *testing.T) {
	u, _ := opened(filepath.Join(t.TempDir(), "usage.json"), "1")
	u.Share(true)
	first := u.kept.Client
	u.Share(false)
	if u.kept.Client != "" {
		t.Error("the client id was kept after sharing turned off")
	}
	u.Share(true)
	if u.kept.Client == "" || u.kept.Client == first {
		t.Error("turning sharing on again did not make a new client id")
	}
}

func TestCountryOf(t *testing.T) {
	for tag, want := range map[string]string{"en-IN": "IN", "en": "", "es_ES": "ES", "zh-Hans-CN": "CN", "": ""} {
		if got := countryOf(tag); got != want {
			t.Errorf("countryOf(%q) = %q, want %q", tag, got, want)
		}
	}
}

func TestOpenWhileOffCountsNothing(t *testing.T) {
	secret = "s"
	u := Open(Options{Config: Config{MeasurementID: "G-1"}, Device: Device{Version: "1"}, File: filepath.Join(t.TempDir(), "usage.json")})
	if u.Sharing() || u.kept.Version != "" {
		t.Errorf("opened while off: sharing=%v version=%q", u.Sharing(), u.kept.Version)
	}
}
