package desktop

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/zalando/go-keyring"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

// service is what the secrets are kept under.
const service = "xenon"

// secretService is the Secret Service's name on the session bus.
const secretService = "org.freedesktop.secrets"

// keyringWait bounds a call to the system's keyring, which waits without end
// for a keyring nobody unlocks.
const keyringWait = 30 * time.Second

// errLocked is why a secret can't be read or kept: the keyring is there but
// stays locked.
var errLocked = &words.Word{Key: "app.keyring_locked"}

// errNoKeyring is why when the Secret Service runs but has no keyring to keep
// secrets in, as after the person deleted the login keyring.
var errNoKeyring = &words.Word{Key: "app.keyring_missing"}

var (
	// overdue counts the keyring calls that ran out of time and still wait.
	overdue atomic.Int32
	// fileMu guards the secrets file.
	fileMu sync.Mutex
)

// Secret returns the secret kept under name, or "" if none is.
func (h Host) Secret(name string) (string, error) {
	if h.inFile() {
		return h.fileSecret(name)
	}
	return fromKeyring(func() (string, error) {
		secret, err := keyring.Get(service, name)
		if errors.Is(err, keyring.ErrNotFound) {
			return "", nil
		}
		return secret, err
	})
}

// SetSecret keeps secret under name, or forgets name's secret when secret is "".
func (h Host) SetSecret(name, secret string) error {
	if h.inFile() {
		return h.setFileSecret(name, secret)
	}
	_, err := fromKeyring(func() (string, error) {
		if secret == "" {
			if err := keyring.Delete(service, name); err != nil && !errors.Is(err, keyring.ErrNotFound) {
				return "", err
			}
			return "", nil
		}
		return "", keyring.Set(service, name, secret)
	})
	return err
}

// fromKeyring makes call on the system's keyring within keyringWait. A call
// that runs out of time is left to finish, as go-keyring can't be cancelled,
// and until it does the next calls fail at once.
func fromKeyring(call func() (string, error)) (string, error) {
	if overdue.Load() > 0 {
		return "", errLocked
	}
	type result struct {
		secret string
		err    error
	}
	done := make(chan result, 1)
	go func() {
		secret, err := call()
		done <- result{secret, err}
	}()
	select {
	case r := <-done:
		if r.err != nil && runtime.GOOS == "linux" {
			// Such as the person dismissing the keyring's unlock prompt.
			log.Printf("secret service: %v", r.err)
			if !hasKeyring() {
				return "", errNoKeyring
			}
			return "", errLocked
		}
		return r.secret, r.err
	case <-time.After(keyringWait):
		overdue.Add(1)
		go func() {
			<-done
			overdue.Add(-1)
		}()
		return "", errLocked
	}
}

// inFile reports whether the secrets are kept in a file only this user may
// read, in the app's own folder: on Linux with no Secret Service at all, and
// from then on, so none are lost when one comes later.
func (h Host) inFile() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	if _, err := os.Stat(h.secretsFile()); err == nil {
		return true
	}
	return !hasSecretService()
}

// hasSecretService reports whether the session bus has a Secret Service,
// running or ready to start.
func hasSecretService() bool {
	bus, err := dbus.SessionBus()
	if err != nil {
		return false
	}
	var running, startable []string
	_ = bus.BusObject().Call("org.freedesktop.DBus.ListNames", 0).Store(&running)
	_ = bus.BusObject().Call("org.freedesktop.DBus.ListActivatableNames", 0).Store(&startable)
	return slices.Contains(running, secretService) || slices.Contains(startable, secretService)
}

// hasKeyring reports whether the Secret Service has a keyring go-keyring
// can use: the one named login, or the default. It answers true when it
// can't tell, so the person is told to unlock it.
func hasKeyring() bool {
	bus, err := dbus.SessionBus()
	if err != nil {
		return true
	}
	service := bus.Object(secretService, "/org/freedesktop/secrets")
	var fallback dbus.ObjectPath
	if err := service.Call("org.freedesktop.Secret.Service.ReadAlias", 0, "default").Store(&fallback); err != nil || fallback != "/" {
		return true
	}
	collections, err := service.GetProperty("org.freedesktop.Secret.Service.Collections")
	if err != nil {
		return true
	}
	paths, _ := collections.Value().([]dbus.ObjectPath)
	return slices.Contains(paths, "/org/freedesktop/secrets/collection/login")
}

func (h Host) secretsFile() string {
	return filepath.Join(h.Dir, "secrets.json")
}

// fileSecret returns the secret kept in the file under name, or "" if none is.
func (h Host) fileSecret(name string) (string, error) {
	fileMu.Lock()
	defer fileMu.Unlock()
	kept, err := h.readFile()
	return kept[name], err
}

// setFileSecret keeps secret in the file under name, or forgets name's when secret is "".
func (h Host) setFileSecret(name, secret string) error {
	fileMu.Lock()
	defer fileMu.Unlock()
	kept, err := h.readFile()
	if err != nil {
		return err
	}
	if secret == "" {
		delete(kept, name)
	} else {
		kept[name] = secret
	}
	return h.writeFile(kept)
}

// readFile reads every secret in the file; the caller holds fileMu.
func (h Host) readFile() (map[string]string, error) {
	kept := map[string]string{}
	body, err := os.ReadFile(h.secretsFile())
	if errors.Is(err, os.ErrNotExist) {
		return kept, nil
	}
	if err != nil {
		return nil, err
	}
	return kept, json.Unmarshal(body, &kept)
}

// writeFile replaces the file with kept, whole or not at all, as it holds
// the device's keys; the caller holds fileMu.
func (h Host) writeFile(kept map[string]string) error {
	body, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(h.Dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(h.Dir, "secrets-*.json") // made readable by this user only
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(body); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), h.secretsFile())
}
