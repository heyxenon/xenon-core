package network

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"io"
	"sync"

	"tailscale.com/ipn"

	"github.com/heyxenon/xenon-core/libxenon/internal/secrets"
)

// stateSecret holds tsnet's state, the device's keys, so a reinstall joins as the same device.
const stateSecret = "network.state"

// secretStore keeps tsnet's state in one secret, gzipped, as Windows' credential store holds only 2.5 KB.
type secretStore struct {
	secrets secrets.Store

	mu    sync.Mutex
	state map[ipn.StateKey][]byte
}

// openStore opens the state kept in c.Secrets.
func openStore(c Config) (*secretStore, error) {
	s := &secretStore{secrets: c.Secrets, state: map[ipn.StateKey][]byte{}}
	kept, err := c.Secrets.Secret(stateSecret)
	if err != nil {
		return nil, err
	}
	if kept == "" {
		return s, nil
	}
	return s, s.decode(kept)
}

// ReadState implements ipn.StateStore.
func (s *secretStore) ReadState(id ipn.StateKey) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	bs, ok := s.state[id]
	if !ok {
		return nil, ipn.ErrStateNotExist
	}
	return bs, nil
}

// WriteState implements ipn.StateStore, saving only a change.
func (s *secretStore) WriteState(id ipn.StateKey, bs []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if bytes.Equal(s.state[id], bs) {
		return nil
	}
	s.state[id] = bytes.Clone(bs)
	return s.save()
}

// empty reports whether the device has never joined, or has left.
func (s *secretStore) empty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.state) == 0
}

// save writes the whole state into the secret; the caller holds s.mu.
func (s *secretStore) save() error {
	raw, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	var zipped bytes.Buffer
	w := gzip.NewWriter(&zipped)
	_, _ = w.Write(raw)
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
