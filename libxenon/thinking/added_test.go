package thinking

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/heyxenon/xenon/libxenon/internal/words"
)

// A GGUF file is added under its name without ".gguf", listed with the
// downloads, and found with its vision file; the same name can't be added
// again.
func TestAddFile(t *testing.T) {
	dir := t.TempDir()
	model, vision := picked(t, "Qwen3-8B-Q4_K_M.GGUF", "GGUF model"), picked(t, "mmproj-F16.gguf", "GGUF vision")
	name, err := AddFile(dir, []PickedFile{vision, model}, func(int64, int64) {})
	if err != nil {
		t.Fatal(err)
	}
	if name != "Qwen3-8B-Q4_K_M" {
		t.Errorf("named %q", name)
	}
	if got, _ := Downloaded(dir); !slices.Equal(got, []string{name}) {
		t.Errorf("listed %v", got)
	}
	gotModel, gotVision, ok := addedFiles(dir, name)
	if raw, _ := os.ReadFile(gotModel); !ok || string(raw) != "GGUF model" || gotVision == "" {
		t.Errorf("found %q and %q", gotModel, gotVision)
	}
	if _, err := AddFile(dir, []PickedFile{model}, func(int64, int64) {}); !isWord(err, "model.file_exists") {
		t.Errorf("added the same name again: %v", err)
	}
}

// Files that aren't GGUF, or aren't one model and at most one vision file,
// are turned away and leave nothing behind.
func TestAddFileRefuses(t *testing.T) {
	dir := t.TempDir()
	model, vision := picked(t, "model.gguf", "GGUF model"), picked(t, "mmproj.gguf", "GGUF vision")
	page, badVision := picked(t, "page.gguf", "<html>"), picked(t, "x-mmproj.gguf", "<html>")
	for _, c := range []struct {
		name   string
		picked []PickedFile
		word   string
	}{
		{"not GGUF", []PickedFile{page}, "model.file_not_gguf"},
		{"vision not GGUF", []PickedFile{model, badVision}, "model.file_not_gguf"},
		{"only a vision file", []PickedFile{vision}, "model.file_pick"},
		{"two models", []PickedFile{model, model}, "model.file_pick"},
		{"nothing", nil, "model.file_pick"},
	} {
		if _, err := AddFile(dir, c.picked, func(int64, int64) {}); !isWord(err, c.word) {
			t.Errorf("%s: got %v, want %s", c.name, err, c.word)
		}
	}
	if left, _ := os.ReadDir(addedDir(dir)); len(left) > 0 {
		t.Errorf("left %v behind", left)
	}
}

// picked is a file the person picked, named name and holding text.
func picked(t *testing.T, name, text string) PickedFile {
	path := filepath.Join(t.TempDir(), "picked")
	os.WriteFile(path, []byte(text), 0o600)
	return PickedFile{Name: name, Path: path}
}

func isWord(err error, key string) bool {
	var w *words.Word
	return errors.As(err, &w) && w.Key == key
}
