package thinking

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A model is listed once downloaded, no more when a file of it is gone, and
// removing it deletes its files.
func TestDownloaded(t *testing.T) {
	dir := t.TempDir()
	file := func(name string) string {
		path := filepath.Join(dir, "localmodels", name)
		os.MkdirAll(filepath.Dir(path), 0o700)
		os.WriteFile(path, []byte("gguf"), 0o600)
		return path
	}
	small, big := file("small.gguf"), file("big.gguf")
	keepDownloaded(dir, "a/small:Q4", []string{small})
	keepDownloaded(dir, "b/big:Q8", []string{big, filepath.Join(dir, "localmodels", "big-2.gguf")})
	if got, _ := Downloaded(dir); !slices.Equal(got, []string{"a/small:Q4"}) {
		t.Errorf("listed %v, want only the model with all its files", got)
	}
	if err := RemoveDownloaded(dir, "a/small:Q4"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(small); err == nil {
		t.Error("its file is still there")
	}
	if got, _ := Downloaded(dir); len(got) > 0 {
		t.Errorf("listed %v after removing it", got)
	}
}
