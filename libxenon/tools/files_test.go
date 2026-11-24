package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReceive(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"", ".", "..", "../evil", "a/b", "/etc/passwd"} {
		if _, err := Receive(folder, name, strings.NewReader("x")); err == nil {
			t.Errorf("%q was taken as a file name", name)
		}
	}
	for _, want := range []string{"report.pdf", "report (2).pdf", "report (3).pdf"} {
		got, err := Receive(folder, "report.pdf", strings.NewReader("x"))
		if err != nil || got != want {
			t.Errorf("got %q, %v; want %q", got, err, want)
		}
	}
	if entries, _ := os.ReadDir(filepath.Dir(folder)); len(entries) != 1 {
		t.Errorf("files landed outside the folder: %v", entries)
	}
}

// Only paths outside the xenon folder ask the app's gate.
func TestResolve(t *testing.T) {
	asked := 0
	d := Device{Files: t.TempDir(), Allow: func(context.Context, string) error {
		asked++
		return errors.New("Xenon needs files")
	}}
	for _, path := range []string{"", "report.pdf", "photos/cat.jpg", filepath.Join(d.Files, "report.pdf")} {
		if _, err := d.resolve(t.Context(), path); err != nil {
			t.Errorf("%q: %v", path, err)
		}
	}
	for _, path := range []string{"../report.pdf", filepath.Dir(d.Files)} {
		if _, err := d.resolve(t.Context(), path); err == nil {
			t.Errorf("%q was reached without asking", path)
		}
	}
	if asked != 2 {
		t.Errorf("the gate was asked %d times, want 2", asked)
	}
}
