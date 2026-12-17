package chats

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

// maxPicture bounds a picture fetched from a peer: far more than a screen
// shot takes.
const maxPicture = 32 << 20

// fetchPictures fetches from peer the pictures chat may still show that
// this device doesn't have. A picture that can't be fetched is only not
// shown.
func (c *Chats) fetchPictures(ctx context.Context, node *network.Node, peer, chat string) {
	hashes, err := c.picturesOf(ctx, chat)
	if err != nil {
		return
	}
	for _, hash := range thinking.StillShown(hashes) {
		if _, err := os.Stat(filepath.Join(c.Pictures(), hash)); err == nil {
			continue
		}
		if err := c.fetchPicture(ctx, node, peer, chat, hash); err != nil {
			log.Printf("chats: couldn't fetch a picture of %s from %s: %v", chat, peer, err)
		}
	}
}

// picturesOf lists the pictures chat's tools returned, in the order the
// model sees them.
func (c *Chats) picturesOf(ctx context.Context, chat string) ([]string, error) {
	events, err := c.eventsSince(ctx, chat, time.Time{})
	var hashes []string
	for _, e := range inTurns(events) {
		hashes = append(hashes, thinking.Pictures(e)...)
	}
	return hashes, err
}

func (c *Chats) fetchPicture(ctx context.Context, node *network.Node, peer, chat, hash string) error {
	path := "/chats/" + url.PathEscape(chat) + "/pictures/" + url.PathEscape(hash)
	req, err := http.NewRequestWithContext(ctx, "GET", node.URL(peer, path), nil)
	if err != nil {
		return err
	}
	resp, err := node.HTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPicture))
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != hash {
		return errors.New("it came damaged")
	}
	return thinking.KeepPicture(c.Pictures(), hash, data)
}

func (c *Chats) servePicture(w http.ResponseWriter, r *http.Request) {
	hash := r.PathValue("hash")
	if len(hash) != sha256.Size*2 || strings.Trim(hash, "0123456789abcdef") != "" {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, filepath.Join(c.Pictures(), hash))
}

// prunePictures deletes the pictures no chat shows any more: those of
// deleted chats, and those older than the newest each chat shows.
func (c *Chats) prunePictures(ctx context.Context) error {
	var chats []string
	err := c.db.WithContext(ctx).Raw("SELECT DISTINCT session_id FROM events WHERE content LIKE '%[picture %'").Scan(&chats).Error
	if err != nil {
		return err
	}
	shown := map[string]bool{}
	for _, chat := range chats {
		hashes, err := c.picturesOf(ctx, chat)
		if err != nil {
			return err
		}
		for _, hash := range thinking.StillShown(hashes) {
			shown[hash] = true
		}
	}
	files, err := os.ReadDir(c.Pictures())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, f := range files {
		if !shown[f.Name()] {
			os.Remove(filepath.Join(c.Pictures(), f.Name()))
		}
	}
	return nil
}
