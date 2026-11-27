package thinking

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// downloadedMu keeps two loads from writing the list of downloads at once.
var downloadedMu sync.Mutex

// downloadedFile is where the local models downloaded into dir are listed,
// by the names they were loaded with and each with its files, so they can be
// offered again by those names.
func downloadedFile(dir string) string {
	return filepath.Join(dir, "localmodels", "downloaded.json")
}

// Downloaded names the local models downloaded into dir whose files are all
// still there, in name order.
func Downloaded(dir string) ([]string, error) {
	downloadedMu.Lock()
	defer downloadedMu.Unlock()
	kept, err := readDownloaded(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for name, files := range kept {
		if allExist(files) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, nil
}

// RemoveDownloaded deletes the files of the local model name from dir.
func RemoveDownloaded(dir, name string) error {
	downloadedMu.Lock()
	defer downloadedMu.Unlock()
	kept, err := readDownloaded(dir)
	if err != nil {
		return err
	}
	files, ok := kept[name]
	if !ok {
		return errors.New("That model isn't downloaded.")
	}
	for _, f := range files {
		if err := os.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	delete(kept, name)
	return writeDownloaded(dir, kept)
}

// keepDownloaded adds the local model name, and its files, to the list of
// downloads in dir.
func keepDownloaded(dir, name string, files []string) error {
	downloadedMu.Lock()
	defer downloadedMu.Unlock()
	kept, err := readDownloaded(dir)
	if err != nil {
		return err
	}
	kept[name] = files
	return writeDownloaded(dir, kept)
}

func readDownloaded(dir string) (map[string][]string, error) {
	kept := map[string][]string{}
	raw, err := os.ReadFile(downloadedFile(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return kept, nil
	}
	if err != nil {
		return nil, err
	}
	return kept, json.Unmarshal(raw, &kept)
}

func writeDownloaded(dir string, kept map[string][]string) error {
	raw, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	path := downloadedFile(dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

func allExist(files []string) bool {
	return len(files) > 0 && !slices.ContainsFunc(files, func(f string) bool {
		_, err := os.Stat(f)
		return err != nil
	})
}
