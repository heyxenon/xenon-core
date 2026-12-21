// Package files lets the model list a device's files and send them to
// another device's xenon folder, through that device's tools.
package files

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon-core/libxenon/internal/wait"
)

// Folder is a device's xenon folder, where the files sent to it arrive: one
// the person sees, such as Downloads.
type Folder struct {
	Dir string
	// Allow asks the person for an access, here "files", unless the app allows it.
	Allow func(ctx context.Context, access string) error
	// Open connects to a device's tools, this one's too.
	Open func(ctx context.Context, device string) (*mcp.ClientSession, error)
	// App, when set, reads every file outside Dir through the app's calls
	// files.folders, files.list, files.open and files.pick: a store build's
	// app reads only folders the person chose, which on Android have no paths.
	App func(ctx context.Context, name string, args map[string]any) (map[string]any, error)
}

// listed is the most files list_files gives, newest first, so a big folder
// doesn't flood the model.
const listed = 100

// The schema is in tools/catalogue/standard/list_files.jsonc.
type listFilesArgs struct {
	Path string `json:"path,omitempty"`
}

type fileList struct {
	Folder string `json:"folder"` // where it is, so the person can be told
	Files  []file `json:"files"`
	Total  int    `json:"total"` // how many are in the folder
}

type file struct {
	Name     string    `json:"name"`
	Folder   bool      `json:"folder,omitempty"`
	Bytes    int64     `json:"bytes,omitempty"`
	Modified time.Time `json:"modified"`
}

// The schema is in tools/catalogue/standard/send_files.jsonc.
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

// List is the tool list_files: a folder, newest first.
func (f Folder) List(ctx context.Context, _ *mcp.CallToolRequest, in listFilesArgs) (*mcp.CallToolResult, any, error) {
	if err := os.MkdirAll(f.Dir, 0o755); err != nil {
		return nil, nil, err
	}
	folder, err := f.resolve(ctx, in.Path)
	if err != nil {
		return nil, nil, err
	}
	if f.throughApp(folder) {
		list, err := f.listThroughApp(ctx, folder)
		return nil, list, err
	}
	entries, err := wait.Read(os.ReadDir, folder)
	if err != nil {
		return nil, nil, plainFileError(err, "folder", in.Path)
	}
	files := make([]file, 0, len(entries))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), partPrefix) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, nil, err
		}
		item := file{Name: e.Name(), Modified: info.ModTime()}
		if e.IsDir() {
			item.Folder = true
		} else {
			item.Bytes = info.Size()
		}
		files = append(files, item)
	}
	slices.SortFunc(files, func(a, b file) int { return b.Modified.Compare(a.Modified) })
	return nil, fileList{Folder: folder, Files: files[:min(len(files), listed)], Total: len(files)}, nil
}

// Send is the tool send_files: it sends files to a device's xenon folder
// through that device's tools; sent to this device, they are copied into its
// own. It checks every file first, so a bad one stops the send before any
// file goes.
func (f Folder) Send(ctx context.Context, _ *mcp.CallToolRequest, in sendFilesArgs) (*mcp.CallToolResult, any, error) {
	session, err := f.Open(ctx, in.To)
	if err != nil {
		return nil, nil, err
	}
	defer session.Close()
	sources, err := f.resolveFiles(ctx, in.Files)
	if err != nil {
		return nil, nil, err
	}
	var list sentList
	for i, src := range sources {
		as, err := send(ctx, session, src)
		if err != nil {
			return nil, nil, fmt.Errorf("%s did not take %s: %w", in.To, in.Files[i], err)
		}
		list.Sent = append(list.Sent, sentFile{File: in.Files[i], As: as})
	}
	return nil, list, nil
}

// resolveFiles resolves every path, asking the gate for any outside the xenon
// folder, and checks that each file is there and not too big to take.
func (f Folder) resolveFiles(ctx context.Context, files []string) ([]source, error) {
	sources := make([]source, len(files))
	for i, file := range files {
		src, err := f.source(ctx, file)
		if err != nil {
			return nil, err
		}
		info, err := wait.Read(os.Stat, src.path)
		if err != nil {
			return nil, plainFileError(err, "file", file)
		}
		if info.Size() > largestFile {
			return nil, fmt.Errorf("%s is over 512 MB, the most a device takes.", file)
		}
		sources[i] = src
	}
	return sources, nil
}

// source is where to read the file the model named, and its name.
func (f Folder) source(ctx context.Context, file string) (source, error) {
	if f.App != nil && file == photo {
		return f.openThroughApp(ctx, photo)
	}
	path, err := f.resolve(ctx, file)
	if err != nil || !f.throughApp(path) {
		return source{path: path, name: filepath.Base(path)}, err
	}
	return f.openThroughApp(ctx, path)
}

// inside says whether path is in the xenon folder.
func (f Folder) inside(path string) bool {
	return within(f.Dir, path)
}

// resolve turns a path the model gave into one on disk: a full path stays as
// it is, any other is in the xenon folder. A path outside the xenon folder
// needs the person to allow file access.
func (f Folder) resolve(ctx context.Context, path string) (string, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(f.Dir, path)
	}
	if f.inside(path) {
		return path, nil
	}
	if err := f.Allow(ctx, "files"); err != nil {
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
		return fmt.Errorf("xenon isn't allowed to read the %s %s.", kind, where)
	}
	return err
}
