package files

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// sender is a Folder whose Open reaches to's ReceiveTool in memory, and whose
// gate refuses files.
func sender(t *testing.T, to Folder) Folder {
	s := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	mcp.AddTool(s, ReceiveTool, to.Receive)
	return Folder{
		Dir:   t.TempDir(),
		Allow: func(context.Context, string) error { return errors.New("xenon needs files") },
		Open: func(ctx context.Context, _ string) (*mcp.ClientSession, error) {
			client, server := mcp.NewInMemoryTransports()
			if _, err := s.Connect(ctx, server, nil); err != nil {
				return nil, err
			}
			return mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, client, nil)
		},
	}
}

// A file sent in several pieces lands whole under its own name, and a second
// one of that name beside it.
func TestSend(t *testing.T) {
	phone := Folder{Dir: t.TempDir()}
	mac := sender(t, phone)
	body := strings.Repeat("xenon", piece/2)
	_ = os.WriteFile(filepath.Join(mac.Dir, "notes.txt"), []byte(body), 0o644)
	for _, want := range []string{"notes.txt", "notes (1).txt"} {
		_, got, err := mac.Send(t.Context(), nil, sendFilesArgs{Files: []string{"notes.txt"}, To: "phone"})
		if err != nil || got.(sentList).Sent[0].As != want {
			t.Fatalf("got %+v, %v; want %s", got, err, want)
		}
		if kept, _ := os.ReadFile(filepath.Join(phone.Dir, want)); string(kept) != body {
			t.Errorf("%s holds %d bytes, want %d", want, len(kept), len(body))
		}
	}
	if entries, _ := os.ReadDir(phone.Dir); len(entries) != 2 {
		t.Errorf("the phone kept %v", entries)
	}
}

// Files left where files arrived before move in beside the ones here,
// under names that replace none; parts and folders stay, and so does the
// old folder until it is empty.
func TestMoveFrom(t *testing.T) {
	f := Folder{Dir: filepath.Join(t.TempDir(), "Downloads")}
	old := t.TempDir()
	_ = os.MkdirAll(f.Dir, 0o755)
	_ = os.WriteFile(filepath.Join(f.Dir, "notes.txt"), []byte("here"), 0o644)
	_ = os.WriteFile(filepath.Join(old, "notes.txt"), []byte("old"), 0o644)
	_ = os.WriteFile(filepath.Join(old, partPrefix+"1"), nil, 0o644)
	f.MoveFrom(old)
	if body, _ := os.ReadFile(filepath.Join(f.Dir, "notes (1).txt")); string(body) != "old" {
		t.Errorf("the old notes.txt moved as %q", body)
	}
	if left, _ := os.ReadDir(old); len(left) != 1 || left[0].Name() != partPrefix+"1" {
		t.Errorf("left %v", left)
	}
	_ = os.Remove(filepath.Join(old, partPrefix+"1"))
	f.MoveFrom(old)
	if _, err := os.Stat(old); err == nil {
		t.Error("the empty old folder stayed")
	}
}

// A file on another disk is copied, then removed, as rename can't move it.
func TestMoveFromAnotherDisk(t *testing.T) {
	rename = func(from, to string) error {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: syscall.EXDEV}
	}
	t.Cleanup(func() { rename = os.Rename })
	f := Folder{Dir: t.TempDir()}
	old := t.TempDir()
	_ = os.WriteFile(filepath.Join(old, "photo.jpg"), []byte("photo"), 0o600)
	f.MoveFrom(old)
	if body, _ := os.ReadFile(filepath.Join(f.Dir, "photo.jpg")); string(body) != "photo" {
		t.Errorf("photo.jpg arrived as %q", body)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("the old folder stayed")
	}
}

// A file the gate refuses, one that isn't there or one too big stops the
// send before any file goes.
func TestSendChecksFirst(t *testing.T) {
	phone := Folder{Dir: t.TempDir()}
	mac := sender(t, phone)
	_ = os.WriteFile(filepath.Join(mac.Dir, "notes.txt"), nil, 0o644)
	_ = os.WriteFile(filepath.Join(mac.Dir, "film.mp4"), nil, 0o644)
	_ = os.Truncate(filepath.Join(mac.Dir, "film.mp4"), largestFile+1)
	for bad, want := range map[string]string{
		filepath.Join(t.TempDir(), "notes.txt"): "xenon needs files",
		"missing.txt":                           "There is no file called missing.txt in xenon's folder.",
		"film.mp4":                              "film.mp4 is over 512 MB, the most a device takes.",
	} {
		_, _, err := mac.Send(t.Context(), nil, sendFilesArgs{Files: []string{"notes.txt", bad}, To: "phone"})
		if entries, _ := os.ReadDir(phone.Dir); err == nil || err.Error() != want || len(entries) != 0 {
			t.Errorf("sending %s gave %v after %d files", bad, err, len(entries))
		}
	}
}

// The receiver keeps files to plain names in its folder, adds only to parts
// it is receiving, and drops a part that grows over the cap.
func TestReceive(t *testing.T) {
	f := Folder{Dir: t.TempDir()}
	for _, name := range []string{"", ".", "..", "../evil", "a/b", "/etc/passwd"} {
		if _, _, err := f.Receive(t.Context(), nil, receiveArgs{Name: name, Last: true}); err == nil {
			t.Errorf("%q was taken as a file name", name)
		}
	}
	_ = os.WriteFile(filepath.Join(f.Dir, "notes.txt"), nil, 0o644)
	if _, err := f.add("notes.txt", []byte("x")); err == nil {
		t.Error("a file that isn't arriving was added to")
	}
	part, err := f.add("", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Truncate(filepath.Join(f.Dir, part), largestFile)
	if _, err := f.add(part, []byte("x")); err == nil {
		t.Error("a part grew over the cap")
	}
	if entries, _ := os.ReadDir(f.Dir); len(entries) != 1 {
		t.Errorf("the folder holds %v", entries)
	}
	if entries, _ := os.ReadDir(filepath.Dir(f.Dir)); len(entries) != 1 {
		t.Errorf("files landed outside the folder: %v", entries)
	}
}

// A part left over an hour goes, and no more than mostParts arrive at once.
func TestPartsBounded(t *testing.T) {
	f := Folder{Dir: t.TempDir()}
	old, err := f.add("", nil)
	if err != nil {
		t.Fatal(err)
	}
	long := time.Now().Add(-2 * partLife)
	_ = os.Chtimes(filepath.Join(f.Dir, old), long, long)
	for range mostParts {
		if _, err := f.add("", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(f.Dir, old)); err == nil {
		t.Error("an old part stayed")
	}
	if _, err := f.add("", nil); err == nil {
		t.Error("a part over mostParts was started")
	}
}

// Only paths outside the xenon folder ask the app's gate.
func TestResolve(t *testing.T) {
	asked := 0
	f := Folder{Dir: t.TempDir(), Allow: func(context.Context, string) error {
		asked++
		return errors.New("xenon needs files")
	}}
	for _, path := range []string{"", "report.pdf", "photos/cat.jpg", filepath.Join(f.Dir, "report.pdf")} {
		if _, err := f.resolve(t.Context(), path); err != nil {
			t.Errorf("%q: %v", path, err)
		}
	}
	for _, path := range []string{"../report.pdf", filepath.Dir(f.Dir)} {
		if _, err := f.resolve(t.Context(), path); err == nil {
			t.Errorf("%q was reached without asking", path)
		}
	}
	if asked != 2 {
		t.Errorf("the gate was asked %d times, want 2", asked)
	}
}

// Through the app, a store build sends a file of a folder the person chose
// and a photo they pick, each under its own name, and nothing elsewhere.
func TestSendThroughTheApp(t *testing.T) {
	phone := Folder{Dir: t.TempDir()}
	mac := sender(t, phone)
	mac.Allow = func(context.Context, string) error { return nil }
	held := filepath.Join(t.TempDir(), "fd-7")
	_ = os.WriteFile(held, []byte("pdf"), 0o644)
	mac.App = func(_ context.Context, name string, args map[string]any) (map[string]any, error) {
		switch name {
		case "files.folders":
			return map[string]any{"folders": []string{"/storage/Documents"}}, nil
		case "files.open":
			return map[string]any{"path": held, "name": "report.pdf"}, nil
		case "files.pick":
			return map[string]any{"path": held, "name": "IMG_1.jpg"}, nil
		}
		return nil, errors.New("no call " + name)
	}

	_, got, err := mac.Send(t.Context(), nil, sendFilesArgs{Files: []string{"/storage/Documents/report.pdf", "photo"}, To: "phone"})
	if err != nil {
		t.Fatal(err)
	}
	if sent := got.(sentList).Sent; sent[0].As != "report.pdf" || sent[1].As != "IMG_1.jpg" {
		t.Errorf("sent %+v", sent)
	}
	if _, _, err := mac.Send(t.Context(), nil, sendFilesArgs{Files: []string{"/storage/Music/song.mp3"}, To: "phone"}); err == nil {
		t.Error("sent a file outside the chosen folders")
	}
}
