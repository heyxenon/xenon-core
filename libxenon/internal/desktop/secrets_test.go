package desktop

import (
	"os"
	"runtime"
	"testing"
)

// Secrets once kept in the file stay there, readable by this user only,
// whether or not a Secret Service runs.
func TestSecretsStayInTheirFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux keeps secrets in a file")
	}
	h := Host{Dir: t.TempDir()}
	if err := os.WriteFile(h.secretsFile(), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := h.SetSecret("network.state", "keys"); err != nil {
		t.Fatal(err)
	}
	if got, err := h.Secret("network.state"); err != nil || got != "keys" {
		t.Fatalf("Secret = %q, %v; want the kept keys", got, err)
	}
	info, err := os.Stat(h.secretsFile())
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("the file's mode is %v; want only this user to read it", mode)
	}
	if err := h.SetSecret("network.state", ""); err != nil {
		t.Fatal(err)
	}
	if got, err := h.Secret("network.state"); err != nil || got != "" {
		t.Fatalf("Secret = %q, %v; want it forgotten", got, err)
	}
}
