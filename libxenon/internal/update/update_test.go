package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type server struct {
	*httptest.Server
	list  []byte
	build []byte
	hits  int
}

func serve(t *testing.T, build []byte) *server {
	s := &server{build: build}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits++
		if r.URL.Path == "/latest.json" {
			_, _ = w.Write(s.list)
			return
		}
		_, _ = w.Write(s.build)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *server) publish(t *testing.T, sha string, key ed25519.PrivateKey) {
	list, err := sign(map[string]Release{"android": {Version: "0.2", Build: 7, URL: s.URL + "/xenon.apk", Size: int64(len(s.build)), SHA256: sha}}, key)
	if err != nil {
		t.Fatal(err)
	}
	s.list = list
}

func (s *server) config(key ed25519.PublicKey) Config {
	return Config{ManifestURL: s.URL + "/latest.json", PublicKey: key}
}

func sha(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestASignedNewerBuildIsDownloadedOnce(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	s := serve(t, []byte("a newer xenon"))
	s.publish(t, sha(s.build), priv)
	folder := t.TempDir()

	r, err := Check(context.Background(), s.config(pub), folder, Ask{Platform: "android", Build: 6})
	if err != nil || r.Build != 7 {
		t.Fatalf("got %+v, %v", r, err)
	}
	if got, _ := os.ReadFile(r.File); string(got) != "a newer xenon" {
		t.Fatalf("downloaded %q", got)
	}
	hits := s.hits
	if r.SHA256 != sha(s.build) {
		t.Fatalf("ready without the file's hash: %+v", r)
	}
	if again, _ := Check(context.Background(), s.config(pub), folder, Ask{Platform: "android", Build: 6, Now: true}); again != r || s.hits != hits {
		t.Fatalf("the ready build was fetched again: %+v", again)
	}
	if after, _ := Check(context.Background(), s.config(pub), folder, Ask{Platform: "android", Build: 7}); after.File != "" {
		t.Fatalf("an installed build is still ready: %+v", after)
	}
	if _, err := os.Stat(r.File); !os.IsNotExist(err) {
		t.Fatal("the installed build's download was kept")
	}
}

func TestAListSignedByAnotherKeyIsRefused(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(nil)
	_, other, _ := ed25519.GenerateKey(nil)
	s := serve(t, []byte("a forged xenon"))
	s.publish(t, sha(s.build), other)

	r, err := Check(context.Background(), s.config(pub), t.TempDir(), Ask{Platform: "android", Build: 1})
	if err == nil || r.File != "" {
		t.Fatalf("got %+v, %v", r, err)
	}
}

func TestADownloadThatDoesNotMatchTheListIsThrownAway(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	s := serve(t, []byte("a changed xenon"))
	s.publish(t, sha([]byte("the published xenon")), priv)
	folder := t.TempDir()

	if _, err := Check(context.Background(), s.config(pub), folder, Ask{Platform: "android", Build: 1}); err == nil {
		t.Fatal("a damaged download was accepted")
	}
	if left, _ := filepath.Glob(filepath.Join(folder, "xenon.apk*")); len(left) > 0 {
		t.Fatalf("left %v", left)
	}
}

func TestTheListIsFetchedOnceADayAndNeverUnaskedOnAMeteredNetwork(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	s := serve(t, []byte("xenon"))
	s.publish(t, sha(s.build), priv)
	folder := t.TempDir()
	check := func(a Ask) {
		a.Platform, a.Build = "android", 7 // already up to date, so nothing is kept
		if _, err := Check(context.Background(), s.config(pub), folder, a); err != nil {
			t.Fatal(err)
		}
	}

	check(Ask{Metered: true})
	if s.hits != 0 {
		t.Fatal("fetched on a metered network")
	}
	check(Ask{})
	if s.hits != 1 {
		t.Fatalf("fetched %d times in a day", s.hits)
	}
	check(Ask{Now: true})
	dayAgo := time.Now().Add(-Every)
	_ = os.Chtimes(filepath.Join(folder, "checked"), dayAgo, dayAgo)
	check(Ask{})
	if s.hits != 3 {
		t.Fatalf("fetched %d times, want one each for the day, the click and the next day", s.hits)
	}
}

// sign makes a list as the release tool publishes it.
func sign(releases map[string]Release, key ed25519.PrivateKey) ([]byte, error) {
	body, err := json.Marshal(releases)
	if err != nil {
		return nil, err
	}
	// Compact, so the body keeps the exact bytes the signature covers.
	return json.Marshal(Manifest{Body: body, Sig: ed25519.Sign(key, body)})
}
