package tools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// listed is the most files list_files gives, newest first, so a big folder
// doesn't flood the model.
const listed = 100

// The schema is in catalogue/standard/list_files.jsonc.
type listFilesArgs struct {
	Path string `json:"path,omitempty"`
}

type fileList struct {
	Files []file `json:"files"`
	Total int    `json:"total"` // how many are in the folder
}

type file struct {
	Name     string    `json:"name"`
	Folder   bool      `json:"folder,omitempty"`
	Bytes    int64     `json:"bytes,omitempty"`
	Modified time.Time `json:"modified"`
}

// The schema is in catalogue/standard/send_files.jsonc.
type sendFilesArgs struct {
	Files []string `json:"files"`
	To    string   `json:"to"`
}

type sentList struct {
	Sent []sentFile `json:"sent"`
}

type sentFile struct {
	File string `json:"file"`
	As   string `json:"as"` // its name in the other device's xenon folder
}

// listFiles lists a folder, newest first.
func (d Device) listFiles(ctx context.Context, _ *mcp.CallToolRequest, in listFilesArgs) (*mcp.CallToolResult, any, error) {
	if err := os.MkdirAll(d.Files, 0o755); err != nil {
		return nil, nil, err
	}
	folder, err := d.resolve(ctx, in.Path)
	if err != nil {
		return nil, nil, err
	}
	entries, err := readWithinLimit(os.ReadDir, folder)
	if err != nil {
		return nil, nil, plainFileError(err, "folder", in.Path)
	}
	files := make([]file, 0, len(entries))
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			return nil, nil, err
		}
		f := file{Name: e.Name(), Modified: info.ModTime()}
		if e.IsDir() {
			f.Folder = true
		} else {
			f.Bytes = info.Size()
		}
		files = append(files, f)
	}
	slices.SortFunc(files, func(a, b file) int { return b.Modified.Compare(a.Modified) })
	return nil, fileList{Files: files[:min(len(files), listed)], Total: len(files)}, nil
}

// sendFiles sends files to a device's xenon folder; sent to this device, they
// are copied into its own. It checks every file first, so a bad one stops
// the send before any file goes.
func (d Device) sendFiles(ctx context.Context, _ *mcp.CallToolRequest, in sendFilesArgs) (*mcp.CallToolResult, any, error) {
	if err := d.online(ctx, in.To); err != nil {
		return nil, nil, err
	}
	paths, err := d.resolveFiles(ctx, in.Files)
	if err != nil {
		return nil, nil, err
	}
	var list sentList
	for i, path := range paths {
		as, err := d.sendFile(ctx, in.To, path)
		if err != nil {
			return nil, nil, err
		}
		list.Sent = append(list.Sent, sentFile{File: in.Files[i], As: as})
	}
	return nil, list, nil
}

// resolveFiles resolves every path, asking the gate for any outside the xenon
// folder, and checks that each file is there.
func (d Device) resolveFiles(ctx context.Context, files []string) ([]string, error) {
	paths := make([]string, len(files))
	for i, file := range files {
		path, err := d.resolve(ctx, file)
		if err != nil {
			return nil, err
		}
		if _, err := readWithinLimit(os.Stat, path); err != nil {
			return nil, plainFileError(err, "file", file)
		}
		paths[i] = path
	}
	return paths, nil
}

// sendFile sends one file and returns its name on the device it went to.
func (d Device) sendFile(ctx context.Context, device, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return d.Send(ctx, device, filepath.Base(path), f)
}

// resolve turns a path the model gave into one on disk: a full path stays as
// it is, any other is in the xenon folder. A path outside the xenon folder
// needs the person to allow file access.
func (d Device) resolve(ctx context.Context, path string) (string, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(d.Files, path)
	}
	inside, err := filepath.Rel(d.Files, path)
	if err != nil {
		return "", err
	}
	if inside == "." || filepath.IsLocal(inside) {
		return path, nil
	}
	if err := d.Allow(ctx, "files"); err != nil {
		return "", err
	}
	return path, nil
}

// plainFileError says in a sentence what went wrong with a path the model
// gave, naming it as the model did rather than by its place on disk.
func plainFileError(err error, kind, given string) error {
	where := fmt.Sprintf("called %s in xenon's folder", given)
	if filepath.IsAbs(given) {
		where = "at " + given
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("There is no %s %s.", kind, where)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("Xenon isn't allowed to read the %s %s.", kind, where)
	}
	return err
}

// Receive keeps a file another device sent in folder, under its own name or,
// if that is taken, as "name (2).ext" and so on. It returns the name it kept
// it under.
func Receive(folder, name string, body io.Reader) (string, error) {
	if !plainName(name) {
		return "", fmt.Errorf("%q is not a file name.", name)
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", err
	}
	f, err := create(folder, name)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(f, body); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	return filepath.Base(f.Name()), f.Close()
}

// plainName says whether name is a file directly in a folder, so a sender
// can't write anywhere else.
func plainName(name string) bool {
	return name != "." && filepath.IsLocal(name) && filepath.Base(name) == name
}

// create makes a new file for name in folder, never replacing one there.
func create(folder, name string) (*os.File, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	try := name
	for n := 2; ; n++ {
		f, err := os.OpenFile(filepath.Join(folder, try), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if !errors.Is(err, fs.ErrExist) {
			return f, err
		}
		try = fmt.Sprintf("%s (%d)%s", stem, n, ext)
	}
}
