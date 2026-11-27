package network

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"tailscale.com/ipn"
)

// Secrets keeps secrets where only this app can read them and where they
// outlive the app: the Keychain, the credential store, or Android's Block
// Store. bind's Host does it.
type Secrets interface {
	Secret(name string) (string, error) // "" when nothing is kept under name
	SetSecret(name, secret string) error
}

// stateSecret is the secret tsnet's state is kept under: the device's keys,
// so a reinstalled app joins as the device it was rather than a new one.
const stateSecret = "network.state"

// stateFile is where tsnet keeps its state in Dir when the app keeps no
// secrets.
const stateFile = "tailscaled.state"

// secretStore is tsnet's state kept in one secret: a JSON map of its keys,
// gzipped, as Windows' credential store holds only 2.5 KB a secret.
type secretStore struct {
	secrets Secrets

	mu    sync.Mutex
	state map[ipn.StateKey][]byte
}

// openStore opens the state in c.Secrets, moving into it the state files in
// c.Dir from before the app kept its state there.
func openStore(c Config) (*secretStore, error) {
	s := &secretStore{secrets: c.Secrets, state: map[ipn.StateKey][]byte{}}
	kept, err := c.Secrets.Secret(stateSecret)
	if err != nil {
		return nil, err
	}
	if kept != "" {
		return s, s.decode(kept)
	}
	moved, err := s.moveFrom(filepath.Join(c.Dir, stateFile))
	if err != nil || !moved {
		return s, err
	}
	return s, os.Remove(filepath.Join(c.Dir, stateFile))
}

// moveFrom reads the state tsnet kept in file into the secret, and reports
// whether there was any.
func (s *secretStore) moveFrom(file string) (bool, error) {
	raw, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(raw, &s.state); err != nil {
		return false, err
	}
	return true, s.save()
}

// ReadState is tsnet's read of the state kept under id.
func (s *secretStore) ReadState(id ipn.StateKey) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	bs, ok := s.state[id]
	if !ok {
		return nil, ipn.ErrStateNotExist
	}
	return bs, nil
}

// WriteState is tsnet's write of bs under id.
func (s *secretStore) WriteState(id ipn.StateKey, bs []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if bytes.Equal(s.state[id], bs) {
		return nil
	}
	s.state[id] = bytes.Clone(bs)
	return s.save()
}

// empty reports whether the store holds no state: the device has never
// joined, or it left.
func (s *secretStore) empty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.state) == 0
}

// save writes the whole state into the secret. The caller holds s.mu, or
// has the store to itself.
func (s *secretStore) save() error {
	raw, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	var zipped bytes.Buffer
	w := gzip.NewWriter(&zipped)
	w.Write(raw)
	if err := w.Close(); err != nil {
		return err
	}
	return s.secrets.SetSecret(stateSecret, base64.StdEncoding.EncodeToString(zipped.Bytes()))
}

// decode reads the state from the secret's text.
func (s *secretStore) decode(kept string) error {
	zipped, err := base64.StdEncoding.DecodeString(kept)
	if err != nil {
		return err
	}
	r, err := gzip.NewReader(bytes.NewReader(zipped))
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, &s.state)
}
