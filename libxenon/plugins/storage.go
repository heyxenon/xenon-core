package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dop251/goja"
	"tailscale.com/atomicfile"
)

const storageMost = 1 << 20 // how much a plugin may keep, as JSON

// storage is what one plugin keeps between its runs, by key, as
// plugins/storage/<name>.json. A run changes it in memory, and it is saved
// once the run succeeds.
type storage map[string]any

func (p *Plugins) storageFile(name string) string {
	return filepath.Join(p.Dir, "storage", name+".json")
}

// openStorage is what the plugin called name keeps. Storage that can't be
// read starts again empty, with the reason, so the plugin isn't stuck.
func (p *Plugins) openStorage(name string) (storage, error) {
	kept := storage{}
	data, err := os.ReadFile(p.storageFile(name))
	if errors.Is(err, os.ErrNotExist) {
		return kept, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &kept)
	}
	if err != nil {
		return storage{}, fmt.Errorf("What the plugin kept couldn't be read, so it starts again empty: %v", err)
	}
	return kept, nil
}

// saveStorage keeps what a run left in storage, unless the plugin was
// removed meanwhile.
func (p *Plugins) saveStorage(name string, kept storage) error {
	data, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	if len(data) > storageMost {
		return errors.New("A plugin keeps 1 MB at most.")
	}
	file, err := p.file(name)
	if err != nil {
		return err
	}
	p.mu.Lock()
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
