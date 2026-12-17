// Package update fetches a newer xenon for the apps that update themselves,
// checks it is the one xenon signed, and tells the app it is ready to
// install. Each app installs it its own way.
package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

// Config is xenon.jsonc's "update": where the signed list of releases is and
// the key it is signed with.
type Config struct {
	ManifestURL string `json:"manifestUrl"`
	PublicKey   []byte `json:"publicKey"` // ed25519, base64 in JSON
}

// Release is one platform's newest build in the list.
type Release struct {
	Version string `json:"version"`
	Build   int64  `json:"build"`
	URL     string `json:"url"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
}

// Manifest is the list as published: the releases by platform, as JSON, and
// the signature over exactly those bytes.
type Manifest struct {
	Body json.RawMessage `json:"body"`
	Sig  []byte          `json:"sig"`
}

// Ready is a downloaded and checked build, or nothing when File is "".
// SHA256 lets an installer that runs as root check the file once more.
type Ready struct {
	Version string `json:"version,omitempty"`
	Build   int64  `json:"build,omitempty"`
	File    string `json:"file,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
}

// Ask is what the app knows: which list entry it installs, its own build,
// and whether the network costs the person.
type Ask struct {
	Platform string `json:"platform"` // e.g. "android" or "linux-x86_64"
	Build    int64  `json:"build"`
	Metered  bool   `json:"metered"`
	Now      bool   `json:"now"` // the person asked, so neither the day nor the network holds it back
}

// Every is how often the list is fetched without being asked.
const Every = 24 * time.Hour

// listWait bounds fetching the list, which is small; a download may take long.
const listWait = 30 * time.Second

var (
	client  = &http.Client{Timeout: time.Hour}
	running sync.Mutex // one check at a time, so two never write the same file

	unreachable = &words.Word{Key: "general.update_unreachable"}
	busy        = &words.Word{Key: "general.update_busy"}
	failed      = &words.Word{Key: "general.update_failed"}
)

// Check returns the build waiting in folder, or fetches the list and
// downloads a newer build than a.Build. It returns an empty Ready when there
// is none, or when it isn't time to look yet. Its errors are words.
func Check(ctx context.Context, c Config, folder string, a Ask) (Ready, error) {
	if !running.TryLock() {
		return Ready{}, busy
	}
	defer running.Unlock()
	r, err := check(ctx, c, folder, a)
	var word *words.Word
	if err != nil && !errors.As(err, &word) {
		return Ready{}, failed // the folder couldn't be written, such as a full disk
	}
	return r, err
}

func check(ctx context.Context, c Config, folder string, a Ask) (Ready, error) {
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return Ready{}, err
	}
	if r, ok := waiting(folder, a.Build); ok {
		return r, nil
	}
	checked := filepath.Join(folder, "checked")
	if !a.Now && !due(checked, a) {
		return Ready{}, nil
	}
	if err := os.WriteFile(checked, nil, 0o644); err != nil {
		return Ready{}, err
	}
	listCtx, cancel := context.WithTimeout(ctx, listWait)
	rel, err := newest(listCtx, c, a.Platform)
	cancel()
	if err != nil || rel.Build <= a.Build {
		return Ready{}, err
	}
	file := filepath.Join(folder, path.Base(rel.URL))
	if err := download(ctx, rel, file); err != nil {
		return Ready{}, err
	}
	r := Ready{Version: rel.Version, Build: rel.Build, File: file, SHA256: strings.ToLower(rel.SHA256)}
	saved, _ := json.Marshal(r)
	return r, os.WriteFile(filepath.Join(folder, "ready.json"), saved, 0o644)
}

// waiting is the build downloaded earlier, if it is still newer than the
// app. One the app already runs is deleted to give the space back.
func waiting(folder string, build int64) (Ready, bool) {
	at := filepath.Join(folder, "ready.json")
	var r Ready
	if saved, err := os.ReadFile(at); err != nil || json.Unmarshal(saved, &r) != nil {
		return Ready{}, false
	}
	if _, err := os.Stat(r.File); err == nil && r.Build > build {
		return r, true
	}
	os.Remove(r.File)
	os.Remove(at)
	return Ready{}, false
}

// due says a day has passed since the last look, on a network that doesn't
// cost the person.
func due(checked string, a Ask) bool {
	if a.Metered {
		return false
	}
	seen, err := os.Stat(checked)
	return err != nil || time.Since(seen.ModTime()) >= Every
}

// verify reads a signed list and returns its releases, or an error when key
// didn't sign it.
func verify(raw []byte, key ed25519.PublicKey) (map[string]Release, error) {
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, &words.Word{Key: "general.update_unsigned"}
	}
	if len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, m.Body, m.Sig) {
		return nil, &words.Word{Key: "general.update_unsigned"}
	}
	var all map[string]Release
	return all, json.Unmarshal(m.Body, &all)
}

// newest is platform's entry in the signed list.
func newest(ctx context.Context, c Config, platform string) (Release, error) {
	resp, err := get(ctx, c.ManifestURL)
	if err != nil {
		return Release{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Release{}, unreachable
	}
	all, err := verify(raw, c.PublicKey)
	return all[platform], err
}

// download writes the release to file only once its size and hash match
// the signed list.
func download(ctx context.Context, rel Release, file string) error {
	resp, err := get(ctx, rel.URL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	part := file + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(resp.Body, rel.Size+1))
	if closed := f.Close(); err == nil {
		err = closed
	}
	if err != nil {
		os.Remove(part)
		return unreachable
	}
	if n != rel.Size || !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), rel.SHA256) {
		os.Remove(part)
		return &words.Word{Key: "general.update_damaged"}
	}
	return os.Rename(part, file)
}

func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, unreachable
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, unreachable
	}
	return resp, nil
}
