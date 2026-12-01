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

	"github.com/heyxenon/xenon/libxenon/internal/secrets"
	"github.com/heyxenon/xenon/libxenon/internal/words"
	"github.com/heyxenon/xenon/libxenon/network"
)

// An iPhone's keyboard rings its doorbell to wake xenon there. Anyone nearby
// can ring a Bluetooth LE doorbell, so each ring is signed with a secret the
// keyboard keeps for each pairing, which the iPhone fetches from it over the
// network: the iPhone shows only a ring that verifies, and answers with a
// signature of its own, which the keyboard checks. Neither names the iPhone.

// doorbells is the app secret under which an iPhone keeps its keyboards'
// doorbell secrets, for its app to check rings with before Go is up.
const doorbells = "doorbells"

// Doorbells is what an iPhone keeps under doorbells, e.g.
// {"device":"iphone","keyboards":{"pixel":"<secret, base64>"}}.
type Doorbells struct {
	Device    string            `json:"device"`    // this iPhone's name, which rings are signed for
	Keyboards map[string][]byte `json:"keyboards"` // each keyboard's doorbell secret
}

// sign is what a ring or its answer carries to prove it knows secret: the
// first half of HMAC-SHA256 of "<what> <target> <number>", in hex.
func sign(secret []byte, what, target string, number int64) string {
	mac := hmac.New(sha256.New, secret)
	fmt.Fprintf(mac, "%s %s %d", what, target, number)
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

// Ring rings the doorbell a buddy serves beside its keyboard: this device's,
// or via's when it names another. It says "<number> <signature>" and returns
// once target's xenon, woken, answers with its own signature, which the app's
// radio waits 10 s for. It takes no control: nothing is pressed.
func (b *Buddy) Ring(ctx context.Context, target, via string) error {
	if via != "" && via != b.node.Name {
		return answered(via, b.node.Call(ctx, via, "POST", ringPath+target, nil, nil))
	}
	secret, err := b.secretOf(target)
	if err != nil {
		return err
	}
	number := time.Now().UnixMilli() // later than any ring before, which the iPhone requires
	return b.radio(Op{
		Do:     "ring",
		Device: target,
		Bell:   fmt.Sprintf("%d %s", number, sign(secret, "ring", target, number)),
		Answer: sign(secret, "answer", target, number),
	})
}

// secretOf is the doorbell secret of this device's pairing with target,
// made the first time it is asked for.
func (b *Buddy) secretOf(target string) ([]byte, error) {
	var p pairing
	if b.db.Limit(1).Find(&p, "device = ?", target); p.Name == "" {
		return nil, &words.Word{Key: "bluetooth.not_paired", Args: words.Args{"device": target}}
	}
	if len(p.Secret) == 0 {
		p.Secret = make([]byte, 32)
		rand.Read(p.Secret)
		if err := b.db.Save(&p).Error; err != nil {
			return nil, err
		}
	}
	return p.Secret, nil
}

// LearnBells keeps in keep, under doorbells, the doorbell secret of each of
// this device's keyboards among peers: it fetches one when a keyboard comes
// to list this device among its pairings, and drops one whose keyboard, as
// far as its state tells, no longer does. A run while another runs does
// nothing.
func (b *Buddy) LearnBells(ctx context.Context, peers []network.Peer, keep secrets.Store) error {
	if !b.learning.TryLock() {
		return nil
	}
	defer b.learning.Unlock()
	kept, err := keep.Secret(doorbells) // "" when nothing is kept yet
	if err != nil {
		return err
	}
	bells := Doorbells{Device: b.node.Name, Keyboards: map[string][]byte{}}
	if kept != "" {
		if err := json.Unmarshal([]byte(kept), &bells); err != nil {
			return err
		}
	}
	bells.Device = b.node.Name
	linked := b.node.Linked()
	for _, p := range peers {
		if !slices.Contains(linked, p.Name) {
			continue // its state is fresh only while linked: it may list this device still
		}
		listed := slices.Contains(p.State.BuddyFor, b.node.Name)
		gained := listed && !b.listedBy[p.Name]
		b.listedBy[p.Name] = listed
		switch {
		case gained && p.State.Doorbell:
			var secret []byte
			if b.node.Call(ctx, p.Name, "GET", bellPath+b.node.Name, nil, &secret) == nil && len(secret) > 0 {
				bells.Keyboards[p.Name] = secret
			}
		case !listed: // linked, so p.State is fresh, and it no longer lists this device
			delete(bells.Keyboards, p.Name)
		}
	}
	body, _ := json.Marshal(bells)
	if string(body) == kept {
		return nil
	}
	return keep.SetSecret(doorbells, string(body))
}

// serveBell is the peers' GET /bell/{target}: target, and only target,
// fetches the doorbell secret of its pairing with this device.
func (b *Buddy) serveBell(w http.ResponseWriter, r *http.Request) {
	target := r.PathValue("target")
	if network.Caller(r) != target {
		notYours := &words.Word{Key: "bluetooth.not_your_bell", Args: words.Args{"device": target}}
		http.Error(w, notYours.Error(), http.StatusForbidden)
		return
	}
	secret, err := b.secretOf(target)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	json.NewEncoder(w).Encode(secret)
}
