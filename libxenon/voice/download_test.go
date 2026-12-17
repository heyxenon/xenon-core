package voice

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// Get downloads only the parts that aren't there in full, from their
// commit, and ends at 100 percent.
func TestGetDownloadsWhatIsMissing(t *testing.T) {
	served := map[string]string{"/o/r/resolve/c1/a.onnx": "aaaa", "/o/r/resolve/c1/b.onnx": "bbbbbb"}
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		_, _ = w.Write([]byte(served[r.URL.Path]))
	}))
	defer server.Close()
	was := hub
	hub = server.URL
	defer func() { hub = was }()
	part := func(file, body string) Part {
		sum := sha256.Sum256([]byte(body))
		return Part{"o/r", "c1", File{file, int64(len(body)), hex.EncodeToString(sum[:])}}
	}
	parts := []Part{part("a.onnx", "aaaa"), part("b.onnx", "bbbbbb")}
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Dir(parts[0].Path(dir)), 0o700)
	_ = os.WriteFile(parts[0].Path(dir), []byte("aaaa"), 0o600)
	last := 0
	if err := Get(t.Context(), dir, parts, func(p int) { last = p }); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(parts[1].Path(dir)); string(got) != "bbbbbb" || len(asked) != 1 || asked[0] != "/o/r/resolve/c1/b.onnx" || last != 100 {
		t.Fatalf("asked %v, got %q, ended at %d%%", asked, got, last)
	}
}
