package chats

import (
	"context"
	"log"

	"gorm.io/gorm/clause"

	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

// Lease names the device that runs a chat's turns, so that one turn runs
// at a time. Its holder keeps it until it hands the idle chat to the device
// a message comes from, or another device takes it over because its link
// to the holder is down. Epoch counts those changes, so the newer of two
// leases is the one with the higher epoch, and of two with the same, as
// devices a network cut kept apart may make, the one whose holder sorts
// first: every device settles alike.
type Lease struct {
	Holder string `json:"holder,omitempty"`
	Epoch  int64  `json:"epoch,omitempty"`
}

func (l Lease) newer(than Lease) bool {
	if l.Epoch != than.Epoch {
		return l.Epoch > than.Epoch
	}
	return l.Holder != "" && than.Holder != "" && l.Holder < than.Holder
}

// lease is this device's view of chat's lease.
func (c *Chats) lease(ctx context.Context, chat string) (Lease, error) {
	var rows []chatRow
	if err := c.db.WithContext(ctx).Where("id = ?", chat).Limit(1).Find(&rows).Error; err != nil || len(rows) == 0 {
		return Lease{}, err
	}
	return Lease{Holder: rows[0].Holder, Epoch: rows[0].Epoch}, nil
}

func (c *Chats) setLease(ctx context.Context, chat string, l Lease) error {
	row := chatRow{ID: chat, Holder: l.Holder, Epoch: l.Epoch}
	keep := clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"holder", "epoch"})}
	return c.db.WithContext(ctx).Clauses(keep).Create(&row).Error
}

// claim makes this device the holder of chat's lease, unless it is
// already, and tells the peers. Only the device that holds the chat may,
// or one whose link to the holder is down.
func (c *Chats) claim(ctx context.Context, chat string) error {
	return c.handTo(ctx, chat, c.config.Device())
}

// handTo makes device the holder of chat's lease, unless it is already,
// and tells the peers.
func (c *Chats) handTo(ctx context.Context, chat, device string) error {
	l, err := c.lease(ctx, chat)
	if err != nil || l.Holder == device {
		return err
	}
	if err := c.setLease(ctx, chat, Lease{Holder: device, Epoch: l.Epoch + 1}); err != nil {
		return err
	}
	c.tellPeers(chat)
	return nil
}

// hearLease takes a peer's lease of chat if it is newer than this device's.
// Should it name another holder while a turn of the chat runs here, the
// chat was taken over, and the turn stops: it closes its open calls, and
// the chat's messages still waiting here go to the new holder.
func (c *Chats) hearLease(ctx context.Context, chat string, theirs Lease) error {
	mine, err := c.lease(ctx, chat)
	if err != nil || !theirs.newer(mine) {
		return err
	}
	if err := c.setLease(ctx, chat, theirs); err != nil {
		return err
	}
	if theirs.Holder != c.config.Device() && c.stopHere(chat) {
		log.Printf("chats: %s took over %s, so its turn here stops", theirs.Holder, chat)
	}
	c.ring() // to hand on what waits here
	return nil
}

// holder names the device that runs chat's turns: its lease's holder, or,
// for a chat no device has held yet, the device that wrote its first event,
// which every copy agrees on. It is "" for a chat with neither, which no
// other device has heard of yet.
func (c *Chats) holder(ctx context.Context, chat string) string {
	if l, _ := c.lease(ctx, chat); l.Holder != "" {
		return l.Holder
	}
	var first []string
	c.db.WithContext(ctx).Raw("SELECT json_extract(custom_metadata, '$.device') FROM events "+
		"WHERE app_name = ? AND user_id = ? AND session_id = ? AND coalesce(json_extract(custom_metadata, '$.device'), '') != '' "+
		"ORDER BY timestamp, id LIMIT 1", thinking.AppName, thinking.UserID, chat).Scan(&first)
	if len(first) == 0 {
		return ""
	}
	return first[0]
}

// heldElsewhere reports whether another device holds chat's lease.
func (c *Chats) heldElsewhere(ctx context.Context, chat string) bool {
	h := c.holder(ctx, chat)
	return h != "" && h != c.config.Device()
}
