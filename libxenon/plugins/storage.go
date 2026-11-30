package plugins

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/dop251/goja"
	"tailscale.com/atomicfile"
)

const storageMost = 1 << 20 // how much a plugin may keep, as JSON

// storage is what one plugin keeps between its runs, by key, as
// plugins/storage/<name>.json. A plugin runs one at a time, so a run has
// its file to itself.
type storage struct {
	file string
	kept map[string]any
}

func (p *Plugins) storageFile(name string) string {
	return filepath.Join(p.Dir, "storage", name+".json")
}

func openStorage(file string) (*storage, error) {
	s := &storage{file: file, kept: map[string]any{}}
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	return s, json.Unmarshal(data, &s.kept)
}

// get is undefined for a key never set, as for a missing property in JS.
func (s *storage) get(key string) any {
	if value, ok := s.kept[key]; ok {
		return value
	}
	return goja.Undefined()
}

func (s *storage) set(key string, value any) error {
	was, had := s.kept[key]
	s.kept[key] = value
	if err := s.save(); err != nil {
		if had {
			s.kept[key] = was
		} else {
			delete(s.kept, key)
		}
		return err
	}
	return nil
}

func (s *storage) remove(key string) error {
	delete(s.kept, key)
	return s.save()
}

func (s *storage) save() error {
	data, err := json.Marshal(s.kept)
	if err != nil {
		return err
	}
	if len(data) > storageMost {
		return errors.New("A plugin keeps 1 MB at most.")
	}
	if err := os.MkdirAll(filepath.Dir(s.file), 0o755); err != nil {
		return err
	}
	return atomicfile.WriteFile(s.file, data, 0o644)
}

// js is xenon.storage as code sees it: get, set and remove, which throw
// when the plugin keeps too much.
func (s *storage) js(vm *goja.Runtime) map[string]any {
	throwing := func(err error) {
		if err != nil {
			panic(vm.NewGoError(err))
		}
	}
	return map[string]any{
		"get":    s.get,
		"set":    func(key string, value any) { throwing(s.set(key, value)) },
		"remove": func(key string) { throwing(s.remove(key)) },
	}
}
