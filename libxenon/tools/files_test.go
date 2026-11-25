package tools

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/heyxenon/xenon/libxenon/network"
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

// A file the gate refuses, or one that isn't there, stops the send before
// any file goes.
func TestSendFilesChecksFirst(t *testing.T) {
	sent := 0
	d := Device{
		Files:    t.TempDir(),
		SelfName: func() (string, error) { return "mac", nil },
		Peers: func(context.Context) ([]network.Peer, error) {
			return []network.Peer{{Name: "phone", Online: true}}, nil
		},
		Send: func(context.Context, string, string, io.Reader) (string, error) {
			sent++
			return "", nil
		},
		Allow: func(context.Context, string) error { return errors.New("Xenon needs files") },
	}
	os.WriteFile(filepath.Join(d.Files, "notes.txt"), nil, 0o644)
	for bad, want := range map[string]string{
		filepath.Join(t.TempDir(), "notes.txt"): "Xenon needs files",
		"missing.txt":                           "There is no file called missing.txt in xenon's folder.",
	} {
		_, _, err := d.sendFiles(t.Context(), nil, sendFilesArgs{Files: []string{"notes.txt", bad}, To: "phone"})
		if err == nil || err.Error() != want || sent != 0 {
			t.Errorf("sending %s gave %v after %d files", bad, err, sent)
		}
	}
}
