package files

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// largestFile is the biggest file a device takes from another.
const largestFile = 512 << 20

// piece is how much of a file goes in one call, so neither device holds a
// whole file in memory; in base64 it stays under go-sdk's 4 MiB request cap.
const piece = 2 << 20

// partPrefix hides from list_files a file still arriving, or one a sender dropped midway.
const partPrefix = ".receiving-"

// partLife is how long a part waits for its next piece before it goes, as
// one a sender dropped midway; mostParts and mostPartsSize bound the parts
// kept at once, so senders can't fill the disk.
const (
	partLife      = time.Hour
	mostParts     = 16
	mostPartsSize = 4 * largestFile
)

// ReceiveTool is how a device takes a file another device sends, a piece at
// a time. It isn't in the catalogue, so no model is offered it.
var ReceiveTool = &mcp.Tool{Name: "receive_file", Description: "Takes a piece of a file another device sends."}

type receiveArgs struct {
	Name string `json:"name"`           // the file's name on the sender
	Data string `json:"data"`           // the piece, in base64
	Part string `json:"part,omitempty"` // the file kept so far, empty for the first piece
	Last bool   `json:"last,omitempty"`
}

type received struct {
	Part string `json:"part,omitempty"`
	As   string `json:"as,omitempty"` // the name it was kept under, once the last piece came
}

// Receive keeps one piece of a file another device sends. Once the last
// piece came, the file takes its own name or, if that is taken,
// "name (1).ext" and so on.
func (f Folder) Receive(_ context.Context, _ *mcp.CallToolRequest, in receiveArgs) (*mcp.CallToolResult, any, error) {
	if !plainName(in.Name) {
		return nil, nil, fmt.Errorf("%q is not a file name.", in.Name)
	}
	data, err := base64.StdEncoding.DecodeString(in.Data)
	if err != nil {
		return nil, nil, err
	}
	part, err := f.add(in.Part, data)
	if err != nil {
		return nil, nil, err
	}
	if !in.Last {
		return nil, received{Part: part}, nil
	}
	as, err := keep(f.Dir, in.Name, filepath.Join(f.Dir, part))
	if err != nil {
		os.Remove(filepath.Join(f.Dir, part))
		return nil, nil, err
	}
	return nil, received{As: as}, nil
}

// add writes data to the end of part, or to a new part when part is "", and
// returns the part's name. A part that would grow over largestFile is gone.
func (f Folder) add(part string, data []byte) (string, error) {
	count, size := f.sweep()
	if part == "" && count >= mostParts || size+int64(len(data)) > mostPartsSize {
		return "", errors.New("Too many files are arriving here at once. Try again later.")
	}
	file, err := f.openPart(part)
	if err != nil {
		return "", err
	}
	info, err := file.Stat()
	if err == nil && info.Size()+int64(len(data)) > largestFile {
		err = errors.New("The file is over 512 MB, the most a device takes.")
	}
	if err == nil {
		_, err = file.Write(data)
	}
	if err = errors.Join(err, file.Close()); err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return filepath.Base(file.Name()), nil
}

// sweep removes the parts older than partLife, and counts the rest and
// their size.
func (f Folder) sweep() (count int, size int64) {
	entries, _ := os.ReadDir(f.Dir)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), partPrefix) {
			continue // the folder may be Downloads, with many files
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if time.Since(info.ModTime()) > partLife {
			os.Remove(filepath.Join(f.Dir, e.Name()))
			continue
		}
		count++
		size += info.Size()
	}
	return count, size
}

// openPart opens a part to add to, only one this device is receiving, or
// makes a new one when part is "".
func (f Folder) openPart(part string) (*os.File, error) {
	if part == "" {
		if err := os.MkdirAll(f.Dir, 0o755); err != nil {
			return nil, err
		}
		return os.CreateTemp(f.Dir, partPrefix+"*")
	}
	if !plainName(part) || !strings.HasPrefix(part, partPrefix) {
		return nil, fmt.Errorf("%q is not a file being received.", part)
	}
	return os.OpenFile(filepath.Join(f.Dir, part), os.O_WRONLY|os.O_APPEND, 0)
}

// rename is os.Rename, which a test swaps to act as if two folders were on
// two disks.
var rename = os.Rename

// keep moves the file at from into folder under name, never replacing a
// file there, and returns the name it took. A file on another disk, as on
// Android from xenon's own storage to Download, is copied, then removed.
func keep(folder, name, from string) (string, error) {
	f, err := create(folder, name)
	if err != nil {
		return "", err
	}
	f.Close()
	to := f.Name()
	err = rename(from, to)
	// Windows names no error for another disk, so any failure there tries a copy.
	if errors.Is(err, syscall.EXDEV) || err != nil && runtime.GOOS == "windows" {
		err = copyOver(from, to)
	}
	if err != nil {
		os.Remove(to)
		return "", err
	}
	return filepath.Base(to), os.Chmod(to, 0o644)
}

// copyOver copies from onto to and removes from only once to is whole on
// disk, so a failure leaves from as it was.
func copyOver(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_TRUNC, 0)
	if err == nil {
		_, err = io.Copy(out, in)
		if err == nil {
			err = out.Sync()
		}
		err = errors.Join(err, out.Close())
	}
	in.Close() // Windows removes no open file
	if err != nil {
		return err
	}
	return os.Remove(from)
}

// MoveFrom moves the files in old, where files arrived before, into f under
// names that replace none there, and removes old once it is empty. A file
// that can't move stays where it was.
func (f Folder) MoveFrom(old string) {
	entries, err := os.ReadDir(old)
	if err != nil || os.MkdirAll(f.Dir, 0o755) != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() && !strings.HasPrefix(e.Name(), partPrefix) {
			_, _ = keep(f.Dir, e.Name(), filepath.Join(old, e.Name()))
		}
	}
	os.Remove(old)
}

// send sends src through a device's ReceiveTool, a piece at a time, and
// returns its name there.
func send(ctx context.Context, session *mcp.ClientSession, src source) (string, error) {
	file, err := os.Open(src.path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	in := receiveArgs{Name: src.name}
	buf := make([]byte, piece)
	for {
		n, err := io.ReadFull(file, buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return "", err
		}
		in.Data, in.Last = base64.StdEncoding.EncodeToString(buf[:n]), err != nil
		got, err := call(ctx, session, in)
		if err != nil || in.Last {
			return got.As, err
		}
		in.Part = got.Part
	}
}

// call sends one piece.
func call(ctx context.Context, session *mcp.ClientSession, in receiveArgs) (received, error) {
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: ReceiveTool.Name, Arguments: in})
	if err != nil {
		return received{}, err
	}
	var text string
	if len(result.Content) > 0 {
		if t, ok := result.Content[0].(*mcp.TextContent); ok {
			text = t.Text
		}
	}
	if result.IsError {
		return received{}, words.OfResult(result.StructuredContent, text)
	}
	var got received
	return got, json.Unmarshal([]byte(text), &got)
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
	for n := 1; ; n++ {
		f, err := os.OpenFile(filepath.Join(folder, try), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if !errors.Is(err, fs.ErrExist) {
			return f, err
		}
		try = fmt.Sprintf("%s (%d)%s", stem, n, ext)
	}
}
