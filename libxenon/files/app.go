package files

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The app's calls for files outside the xenon folder, when Folder.App is set.
const (
	appWait  = 30 * time.Second
	pickWait = 5 * time.Minute // the person picks in the photo picker
)

// photo is the file send_files takes for a photo the person picks.
const photo = "photo"

// opened is a file the app opened: a path Go reads at once, as the app
// closes it after a while, and the file's own name.
type opened struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// source is a file to send: where to read it, and its name.
type source struct {
	path, name string
}

// callApp has the app do name with args and reads its answer into out.
func (f Folder) callApp(ctx context.Context, wait time.Duration, name string, args map[string]any, out any) error {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	said, err := f.App(ctx, name, args)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(said)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// throughApp says whether path, resolved, is read through the app.
func (f Folder) throughApp(path string) bool {
	return f.App != nil && !f.inside(path)
}

// inChosen fails unless path is in a folder the person chose for the app.
func (f Folder) inChosen(ctx context.Context, path string) error {
	var chosen struct{ Folders []string }
	if err := f.callApp(ctx, appWait, "files.folders", map[string]any{}, &chosen); err != nil {
		return err
	}
	if slices.ContainsFunc(chosen.Folders, func(folder string) bool { return within(folder, path) }) {
		return nil
	}
	if len(chosen.Folders) == 0 {
		return errors.New("xenon reads only folders the person chose, and none is chosen yet; they choose them in xenon's Permissions.")
	}
	return fmt.Errorf("xenon reads only the folders the person chose: %s. They choose more in xenon's Permissions.", strings.Join(chosen.Folders, ", "))
}

// listThroughApp is List for a folder only the app reads.
func (f Folder) listThroughApp(ctx context.Context, folder string) (fileList, error) {
	if err := f.inChosen(ctx, folder); err != nil {
		return fileList{}, err
	}
	var got struct{ Files []file }
	if err := f.callApp(ctx, appWait, "files.list", map[string]any{"path": folder}, &got); err != nil {
		return fileList{}, err
	}
	slices.SortFunc(got.Files, func(a, b file) int { return b.Modified.Compare(a.Modified) })
	return fileList{Folder: folder, Files: got.Files[:min(len(got.Files), listed)], Total: len(got.Files)}, nil
}

// openThroughApp has the app open path, or have the person pick a photo.
func (f Folder) openThroughApp(ctx context.Context, path string) (source, error) {
	var got opened
	var err error
	if path == photo {
		err = f.callApp(ctx, pickWait, "files.pick", map[string]any{"kind": photo}, &got)
	} else if err = f.inChosen(ctx, path); err == nil {
		err = f.callApp(ctx, appWait, "files.open", map[string]any{"path": path}, &got)
	}
	return source{path: got.Path, name: filepath.Base(cmp.Or(got.Name, path))}, err
}

// within says whether path is folder or inside it.
func within(folder, path string) bool {
	inside, err := filepath.Rel(folder, path)
	return err == nil && (inside == "." || filepath.IsLocal(inside))
}
