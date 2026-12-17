package local

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

// Get keeps a file only once its SHA-256 is the one asked for, and says a
// file that came down otherwise is damaged.
func TestGet(t *testing.T) {
	served := []byte("a model's weights")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(served) }))
	defer server.Close()
	sum := sha256.Sum256(served)
	path := filepath.Join(t.TempDir(), "in", "model.gguf")
	var read int64
	if err := Get(t.Context(), server.URL, hex.EncodeToString(sum[:]), path, func(n int64) { read += n }); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(served) || read != int64(len(served)) {
		t.Fatalf("got %q, read %d bytes", got, read)
	}
	os.Remove(path)
	err := Get(t.Context(), server.URL, hex.EncodeToString(make([]byte, 32)), path, func(int64) {})
	var said *words.Word
	if !errors.As(err, &said) || said.Key != "model.damaged" || said.Args["file"] != "model.gguf" {
		t.Fatalf("a damaged download ended with %v, want model.damaged", err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("the damaged file was kept")
	}
	if _, err := os.Stat(path + ".part"); err == nil {
		t.Fatal("the damaged .part was kept")
	}
}

// A download that stops short leaves no .part: the next try writes the
// file whole, so a cut one only takes the space.
func TestGetCutShort(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("half"))
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "model.gguf")
	if err := Get(t.Context(), server.URL, "", path, func(int64) {}); err == nil {
		t.Fatal("a cut download ended without an error")
	}
	if _, err := os.Stat(path + ".part"); err == nil {
		t.Fatal("the cut .part was kept")
	}
}
