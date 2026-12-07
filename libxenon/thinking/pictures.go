package thinking

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

const (
	// keptPictures and mostPictures bound the pictures each request shows,
	// the newest. The oldest ones drop out in steps rather than one by one,
	// so most requests start as the one before did and stay cached.
	keptPictures = 2
	mostPictures = 6
)

// pictures keeps the images tools return as files named by their hash, in
// dir. A tool's result stores a note naming each picture, and every request
// shows the model the newest of them, read from dir: on every device and
// after a restart alike, as the chat holds the notes.
type pictures struct{ dir string }

// pictureNote names a picture in a tool's result.
var pictureNote = regexp.MustCompile(`\[picture ([0-9a-f]{64}) ([\w.+-]+/[\w.+-]+)\]`)

// keep is MCP client middleware: it keeps each image of a tool's result in
// dir and puts a note of it in the image's place.
func (p pictures) keep(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if result, ok := res.(*mcp.CallToolResult); ok && err == nil {
			for i, c := range result.Content {
				if image, ok := c.(*mcp.ImageContent); ok {
					result.Content[i] = &mcp.TextContent{Text: "\n" + p.noteOf(image)}
				}
			}
		}
		return res, err
	}
}

// noteOf keeps image in dir and names it; an image that can't be kept is
// only described.
func (p pictures) noteOf(image *mcp.ImageContent) string {
	sum := sha256.Sum256(image.Data)
	hash := hex.EncodeToString(sum[:])
	if err := KeepPicture(p.dir, hash, image.Data); err != nil {
		return fmt.Sprintf("[a picture that couldn't be kept: %v]", err)
	}
	return fmt.Sprintf("[picture %s %s]", hash, image.MIMEType)
}

// KeepPicture writes data to dir under hash unless it is there, whole or
// not at all.
func KeepPicture(dir, hash string, data []byte) error {
	path := filepath.Join(dir, hash)
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, hash+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Pictures lists the hashes of the pictures e's tool results name.
func Pictures(e *session.Event) []string {
	var hashes []string
	if e.Content == nil {
		return nil
	}
	for _, p := range e.Content.Parts {
		for _, note := range notesIn(p) {
			hashes = append(hashes, note[1])
		}
	}
	return hashes
}

// PicturesIn lists the hashes of the pictures text names, as a stored
// event's content does.
func PicturesIn(text string) []string {
	var hashes []string
	for _, note := range pictureNote.FindAllStringSubmatch(text, -1) {
		hashes = append(hashes, note[1])
	}
	return hashes
}

// StillShown keeps the newest of a chat's pictures, as many as a request
// may show: older ones never show again.
func StillShown(hashes []string) []string {
	return hashes[max(0, len(hashes)-mostPictures):]
}

// notesIn lists the picture notes in a tool's result, each as the note, its
// hash and its MIME type.
func notesIn(p *genai.Part) [][]string {
	if p.FunctionResponse == nil {
		return nil
	}
	output, _ := p.FunctionResponse.Response["output"].(string)
	return pictureNote.FindAllStringSubmatch(output, -1)
}

// show runs before each model call: it adds the newest pictures the chat's
// tool results name to the request, each after the result it came with.
func (p pictures) show(_ agent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
	total := 0
	for _, c := range req.Contents {
		for _, part := range c.Parts {
			total += len(notesIn(part))
		}
	}
	step := mostPictures - keptPictures + 1
	skip := max(0, (total-keptPictures)/step*step)
	seen := 0
	for i, c := range req.Contents {
		var images []*genai.Part
		for _, part := range c.Parts {
			for _, note := range notesIn(part) {
				if seen++; seen <= skip {
					continue
				}
				if data, err := os.ReadFile(filepath.Join(p.dir, note[1])); err == nil {
					images = append(images, &genai.Part{InlineData: &genai.Blob{MIMEType: note[2], Data: data}})
				}
			}
		}
		if len(images) > 0 {
			// A new content, so the chat's stored one stays without the images.
			req.Contents[i] = &genai.Content{Role: c.Role, Parts: append(slices.Clone(c.Parts), images...)}
		}
	}
	return nil, nil
}
