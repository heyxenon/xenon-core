package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/dop251/goja"
	"tailscale.com/atomicfile"

	"github.com/heyxenon/xenon/libxenon/internal/words"
)

const storageMost = 1 << 20 // how much a plugin may keep, as JSON

// storage is what one plugin keeps between its runs, by key, as
// plugins/storage/<name>.json. A run changes it in memory, and it is saved
// once the run succeeds.
type storage map[string]any

func (p *Plugins) storageFile(name string) string {
	return filepath.Join(p.Dir, "storage", name+".json")
}

// readStorage is what the plugin called name kept, as JSON, or nothing
// when it kept nothing yet.
func (p *Plugins) readStorage(name string) ([]byte, error) {
	data, err := os.ReadFile(p.storageFile(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

// storageOf is the storage data holds. Data that isn't JSON starts again
// empty, with the reason, so the plugin isn't stuck.
func storageOf(data []byte) (storage, error) {
	kept := storage{}
	if data == nil {
		return kept, nil
	}
	if err := json.Unmarshal(data, &kept); err != nil {
		return storage{}, errors.New(word("plugins.storage_reset", nil))
	}
	if kept == nil {
		return storage{}, nil // the file said null
	}
	return kept, nil
}

// saveStorage keeps what a run left in storage, unless it is what the run
// read, as read, or the plugin was removed meanwhile.
func (p *Plugins) saveStorage(name string, kept storage, read []byte) error {
	data, err := json.Marshal(kept)
	if err != nil {
		return errors.New(word("plugins.storage_not_json", nil))
	}
	if bytes.Equal(data, read) || read == nil && len(kept) == 0 {
		return nil
	}
	if len(data) > storageMost {
		return errors.New(word("plugins.storage_too_big", words.Args{"mb": storageMost >> 20}))
	}
	file, err := p.file(name)
	if err != nil {
		return err
	}
	p.mu.Lock() // as Remove does, so a plugin removed meanwhile stays gone
	defer p.mu.Unlock()
	if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p.storageFile(name)), 0o755); err != nil {
		return err
	}
	return atomicfile.WriteFile(p.storageFile(name), data, 0o644)
}

// get is undefined for a key never set, as for a missing property in JS.
func (s storage) get(key string) any {
	if value, ok := s[key]; ok {
		return value
	}
	return goja.Undefined()
}

func (s storage) set(key string, value any) { s[key] = value }

func (s storage) remove(key string) { delete(s, key) }
