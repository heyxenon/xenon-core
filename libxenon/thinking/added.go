package thinking

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/heyxenon/xenon/libxenon/internal/words"
)

// PickedFile is a file the person picked: its name, e.g.
// "Qwen3-8B-Q4_K_M.gguf", and where to read it: at Path, or from FD, a file
// descriptor that AddFile closes. Android's picker hands an app a file
// descriptor, never a path it can open.
type PickedFile struct {
	Name string
	Path string
	FD   int
}

// gguf is a picked GGUF file, opened and read past its head.
type gguf struct {
	name string
	file *os.File
}

// copying is one file to copy into the models.
type copying struct {
	from *os.File
	to   string
}

// tellEvery is how many bytes are copied between two reports of progress.
const tellEvery = 32 << 20

// AddFile copies a GGUF model file the person picked, and its vision file
// if they picked one too, into dir, lists the model with the ones
// downloaded there, and returns its name: the file's name without ".gguf".
// copied hears how many bytes of all are copied so far.
func AddFile(dir string, picked []PickedFile, copied func(done, all int64)) (string, error) {
	opened, err := openGGUFs(picked)
	defer closeAll(opened)
	if err != nil {
		return "", err
	}
	model, vision, ok := modelAndVision(opened)
	if !ok {
		return "", &words.Word{Key: "model.file_pick"}
	}
	name := filepath.Base(model.name)
	if strings.EqualFold(filepath.Ext(name), ".gguf") {
		name = strings.TrimSuffix(name, filepath.Ext(name))
	}
	files := []copying{{from: model.file, to: filepath.Join(addedDir(dir), name+".gguf")}}
	if vision.file != nil {
		files = append(files, copying{from: vision.file, to: filepath.Join(addedDir(dir), name+".mmproj.gguf")})
	}
	for _, f := range files {
		if _, err := os.Stat(f.to); err == nil {
			return "", &words.Word{Key: "model.file_exists", Args: words.Args{"name": name}}
		}
	}
	if err := os.MkdirAll(addedDir(dir), 0o700); err != nil {
		return "", err
	}
	c := &counter{all: sizes(files), tell: copied}
	var kept []string
	for _, f := range files {
		if err := copyGGUF(f, c); err != nil {
			removeAll(kept)
			return "", err
		}
		kept = append(kept, f.to)
	}
	if err := keepDownloaded(dir, name, kept); err != nil {
		removeAll(kept)
		return "", err
	}
	return name, nil
}

// openGGUFs opens every file picked, so each is closed after, then reads
// its head, failing unless each is a GGUF file, which starts "GGUF".
func openGGUFs(picked []PickedFile) ([]gguf, error) {
	var opened []gguf
	for _, p := range picked {
		file, err := open(p)
		if err != nil {
			return opened, err
		}
		opened = append(opened, gguf{name: p.Name, file: file})
	}
	for _, g := range opened {
		head := make([]byte, 4)
		if _, err := io.ReadFull(g.file, head); err != nil || string(head) != "GGUF" {
			return opened, &words.Word{Key: "model.file_not_gguf"}
		}
	}
	return opened, nil
}

func open(p PickedFile) (*os.File, error) {
	if p.FD > 0 {
		return os.NewFile(uintptr(p.FD), p.Name), nil
	}
	return os.Open(p.Path)
}

// modelAndVision tells the model file from its vision file, which has
// "mmproj" in its name as on Hugging Face; there must be one model file,
// and at most one vision file.
func modelAndVision(opened []gguf) (model, vision gguf, ok bool) {
	for _, g := range opened {
		slot := &model
		if strings.Contains(strings.ToLower(g.name), "mmproj") {
			slot = &vision
		}
		if slot.file != nil {
			return model, vision, false
		}
		*slot = g
	}
	return model, vision, model.file != nil
}

// addedFiles finds the model name if it was added from a file: its model
// file and its vision file, or "" when it has none.
func addedFiles(dir, name string) (model, vision string, ok bool) {
	model = filepath.Join(addedDir(dir), name+".gguf")
	if _, err := os.Stat(model); err != nil {
		return "", "", false
	}
	vision = filepath.Join(addedDir(dir), name+".mmproj.gguf")
	if _, err := os.Stat(vision); err != nil {
		vision = ""
	}
	return model, vision, true
}

func addedDir(dir string) string {
	return filepath.Join(dir, "localmodels", "added")
}

// copyGGUF copies a GGUF file read past its head through a part file, so a
// copy cut short is never taken for a model.
func copyGGUF(f copying, c *counter) error {
	part := f.to + ".part"
	out, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(io.MultiWriter(out, c), io.MultiReader(strings.NewReader("GGUF"), f.from))
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(part, f.to)
	}
	if err != nil {
		os.Remove(part)
		return copyFailed(err)
	}
	return nil
}

func copyFailed(err error) error {
	if errors.Is(err, syscall.ENOSPC) {
		return &words.Word{Key: "model.file_no_room"}
	}
	return &words.Word{Key: "model.file_copy_failed", Args: words.Args{"why": err.Error()}}
}

// counter counts the bytes written through it and tells them now and then.
type counter struct {
	done, told, all int64
	tell            func(done, all int64)
}

func (c *counter) Write(p []byte) (int, error) {
	c.done += int64(len(p))
	if c.done-c.told >= tellEvery {
		c.told = c.done
		c.tell(c.done, c.all)
	}
	return len(p), nil
}

// sizes adds up the sizes of the files to copy; a pipe counts as 0.
func sizes(files []copying) int64 {
	var all int64
	for _, f := range files {
		if info, err := f.from.Stat(); err == nil && info.Mode().IsRegular() {
			all += info.Size()
		}
	}
	return all
}

func closeAll(opened []gguf) {
	for _, g := range opened {
		g.file.Close()
	}
}

func removeAll(files []string) {
	for _, f := range files {
		os.Remove(f)
	}
}
