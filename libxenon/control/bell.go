package control

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/network"
)

// An iPhone's keyboard rings its doorbell to wake xenon there. Anyone nearby
// can ring a Bluetooth LE doorbell, so each ring is signed with a secret the
// keyboard makes for each pairing, which the iPhone fetches from it over the
// network: the iPhone shows only a ring that verifies, and answers with a
// signature of its own, which the keyboard checks.

// bell is the secret of the doorbell of one of this device's keyboards, kept
// on this device, the one the keyboard rings.
type bell struct {
	Keyboard string `gorm:"primaryKey"`
	Secret   []byte
}

// newSecret is a pairing's doorbell secret.
func newSecret() []byte {
	secret := make([]byte, 32)
	rand.Read(secret)
	return secret
}

// sign is what a ring or its answer carries to prove it knows secret: the
// first half of HMAC-SHA256 of "<what> <target> <number>", in hex.
func sign(secret []byte, what, target string, number int64) string {
	mac := hmac.New(sha256.New, secret)
	fmt.Fprintf(mac, "%s %s %d", what, target, number)
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

// Ring rings the doorbell a buddy serves beside its keyboard: this device's,
// or via's when it names another. It says "<target> <number> <signature>",
// and returns once target's xenon, woken, answers with its own signature
// that its notification shows, or ctx ends. It takes no control: nothing is
// pressed.
func (b *Buddy) Ring(ctx context.Context, target, via string) error {
	if via != "" && via != b.node.Name {
		return answered(via, b.node.Call(ctx, via, "POST", ringPath+target, nil, nil))
	}
	secret, err := b.secretOf(target)
	if err != nil {
		return err
	}
	number := time.Now().UnixMilli() // later than any ring before, which the iPhone requires
	ring := Op{
		Do:     "ring",
		Bell:   fmt.Sprintf("%s %d %s", target, number, sign(secret, "ring", target, number)),
		Answer: sign(secret, "answer", target, number),
	}
	rang := make(chan error, 1)
	go func() { rang <- b.radio(ring) }()
	select {
	case err := <-rang:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// secretOf is the doorbell secret of this device's pairing with target.
func (b *Buddy) secretOf(target string) ([]byte, error) {
	var p pairing
	if b.db.Limit(1).Find(&p, "device = ?", target); p.Name == "" {
		return nil, &words.Word{Key: "bluetooth.not_paired", Args: words.Args{"device": target}}
	}
	if len(p.Secret) == 0 {
		return nil, &words.Word{Key: "bluetooth.forgotten", Args: words.Args{"device": target}} // paired before doorbells had secrets
	}
	return p.Secret, nil
}

// Bells are the doorbell secrets of this device's keyboards, by keyboard.
func (b *Buddy) Bells() map[string][]byte {
	var kept []bell
	b.db.Find(&kept)
	bells := map[string][]byte{}
	for _, k := range kept {
		bells[k.Keyboard] = k.Secret
	}
	return bells
}

// LearnBells fetches the doorbell secret of each online keyboard of this
// device among peers that it doesn't have yet, and says whether any came.
func (b *Buddy) LearnBells(ctx context.Context, peers []network.Peer) bool {
	known := b.Bells()
	learnt := false
	for _, p := range peers {
		if !p.Online || !p.State.Doorbell || !slices.Contains(p.State.BuddyFor, b.node.Name) || known[p.Name] != nil {
			continue
		}
		var secret []byte
		if b.node.Call(ctx, p.Name, "GET", bellPath+b.node.Name, nil, &secret) != nil || len(secret) == 0 {
			continue
		}
		learnt = b.db.Save(&bell{Keyboard: p.Name, Secret: secret}).Error == nil || learnt
	}
	return learnt
}

// serveBell is the peers' GET /bell/{target}: target, and only target,
// fetches the doorbell secret of its pairing with this device.
func (b *Buddy) serveBell(w http.ResponseWriter, r *http.Request) {
	target := r.PathValue("target")
	if network.Caller(r) != target {
		http.Error(w, "Only the paired device gets its doorbell's secret.", http.StatusForbidden)
		return
	}
	secret, err := b.secretOf(target)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	json.NewEncoder(w).Encode(secret)
}
