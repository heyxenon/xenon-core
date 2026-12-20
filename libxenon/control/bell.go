package control

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"time"

	"gorm.io/gorm/clause"

	"github.com/heyxenon/xenon-core/libxenon/internal/secrets"
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// A doorbell is a small Bluetooth LE service any device of the network may
// serve, which wakes xenon on an iPhone that iOS paused. Anyone nearby can
// ring one, so each ring is signed with a secret the doorbell keeps for each
// device that listens to it, which that device fetches from it over the
// network: the listener answers only a ring that verifies, with a signature
// of its own, which the doorbell checks. Neither names the listener.

// doorbells is the app secret under which a listener keeps its doorbells'
// secrets, for its app to check rings with before Go is up.
const doorbells = "doorbells"

// keptBells is what a listener keeps under doorbells, e.g.
// {"device":"iphone","bells":{"mac":"<secret, base64>"}}.
type keptBells struct {
	Device string            `json:"device"` // this device's name, which rings are signed for
	Bells  map[string][]byte `json:"bells"`  // each doorbell's secret, by its device
}

// bell is the secret this device's doorbell keeps for one listener.
type bell struct {
	Device string `gorm:"primaryKey"` // the listener
	Secret []byte
}

// Learn waits askFirst before asking a device again which bond is its,
// after it didn't say, and twice as long each time after, up to askAtMost:
// each ask wakes an iPhone.
const (
	askFirst  = 10 * time.Minute
	askAtMost = 24 * time.Hour
)

// ask is when Learn may next ask a device, and how long it waits after that.
type ask struct {
	at   time.Time
	wait time.Duration
}

// sign is what a ring or its answer carries to prove it knows secret: the
// first half of HMAC-SHA256 of "<what> <target> <number>", in hex.
func sign(secret []byte, what, target string, number int64) string {
	mac := hmac.New(sha256.New, secret)
	fmt.Fprintf(mac, "%s %s %d", what, target, number)
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

// Ring rings target's doorbell on this device, or on via when it names
// another. It returns once target's xenon, woken, answers, which the app's
// radio waits 10 s for. It takes no control: nothing is pressed.
func (b *Buddy) Ring(ctx context.Context, target, via string) error {
	if via != "" && via != b.node.Name {
		return answered(via, b.node.Call(ctx, via, "POST", ringPath+target, nil, nil))
	}
	return b.ring("ring", target)
}

// ring has the radio do op, ring or know, with a ring for target signed
// with the secret target fetched.
func (b *Buddy) ring(op, target string) error {
	var kept bell
	if b.db.Limit(1).Find(&kept, "device = ?", target); len(kept.Secret) == 0 {
		return &words.Word{Key: "bluetooth.not_listening", Args: words.Args{"device": target}}
	}
	number := time.Now().UnixMilli() // later than any ring before, which the listener requires
	return b.radio(Op{
		Do:     op,
		Device: target,
		Bell:   fmt.Sprintf("%d %s", number, sign(kept.Secret, "ring", target, number)),
		Answer: sign(kept.Secret, "answer", target, number),
	})
}

// Learn finds which of peers this keyboard is bonded with: it asks each
// listener that holds its doorbell's secret, isn't known yet and is online,
// through the doorbell, and the bond whose link answers is that device's.
// A device that doesn't say is asked again later and later. Runs take turns.
func (b *Buddy) Learn(peers []network.Peer) {
	if own := b.node.StateOf(b.node.Name); !own.Buddy || !own.Doorbell {
		return
	}
	b.learning.Lock()
	defer b.learning.Unlock()
	own := b.node.StateOf(b.node.Name) // read again, as the run before may have learned a bond
	linked := b.node.Linked()
	for _, p := range peers {
		next := b.asked[p.Name]
		if !p.State.Listens || !slices.Contains(linked, p.Name) || slices.Contains(own.BuddyFor, p.Name) || time.Now().Before(next.at) {
			continue
		}
		err := b.ring("know", p.Name)
		if err == nil {
			delete(b.asked, p.Name)
			_ = b.paired(p.Name, p.State.Platform)
			continue
		}
		log.Printf("control: couldn't learn %s's bond: %v", p.Name, err)
		next.wait = min(max(2*next.wait, askFirst), askAtMost)
		b.asked[p.Name] = ask{time.Now().Add(next.wait), next.wait}
	}
	b.relearnSoonest()
}

// relearnSoonest has Learn run again when the soonest wait for an ask ends,
// as no change of peers may come to run it then.
func (b *Buddy) relearnSoonest() {
	var soonest time.Time
	for _, next := range b.asked {
		if next.at.After(time.Now()) && (soonest.IsZero() || next.at.Before(soonest)) {
			soonest = next.at
		}
	}
	if soonest.IsZero() {
		b.relearn.Stop()
		return
	}
	b.relearn.Reset(time.Until(soonest))
}

// learnAgain runs Learn with the peers now.
func (b *Buddy) learnAgain() {
	if peers, err := b.node.Peers(context.Background()); err == nil {
		b.Learn(peers)
	}
}

// LearnBells keeps in keep, under doorbells, the secret of each doorbell
// among peers, when this device listens for them: it fetches one from each
// online doorbell, and drops one whose device left the network or, as its
// fresh state tells, serves none. A run while another runs does nothing.
func (b *Buddy) LearnBells(ctx context.Context, peers []network.Peer, keep secrets.Store) error {
	log.Printf("bells: run listens=%v peers=%d linked=%v", b.node.StateOf(b.node.Name).Listens, len(peers), b.node.Linked())
	if !b.node.StateOf(b.node.Name).Listens || !b.learning.TryLock() {
		log.Printf("bells: skipped (not listening or busy)")
		return nil
	}
	defer b.learning.Unlock()
	kept, err := keep.Secret(doorbells)
	if err != nil {
		log.Printf("bells: secret: %v", err)
	} // "" when nothing is kept yet
	if err != nil {
		return err
	}
	bells := keptBells{Bells: map[string][]byte{}}
	if kept != "" {
		if err := json.Unmarshal([]byte(kept), &bells); err != nil {
			return err
		}
	}
	bells.Device = b.node.Name
	if bells.Bells == nil {
		bells.Bells = map[string][]byte{}
	}
	linked := b.node.Linked()
	for name := range bells.Bells {
		if !slices.ContainsFunc(peers, func(p network.Peer) bool { return p.Name == name }) {
			delete(bells.Bells, name)
		}
	}
	for _, p := range peers {
		if !slices.Contains(linked, p.Name) {
			log.Printf("bells: %s not linked", p.Name)
			continue // its state is fresh only while linked
		}
		if !p.State.Doorbell {
			delete(bells.Bells, p.Name)
			continue
		}
		// Fetched each run, as the doorbell may hold none for this device's current name.
		var secret []byte
		callErr := b.node.Call(ctx, p.Name, "GET", bellPath+b.node.Name, nil, &secret)
		log.Printf("bells: GET %s%s from %s: err=%v len=%d", bellPath, b.node.Name, p.Name, callErr, len(secret))
		if callErr == nil && len(secret) > 0 {
			bells.Bells[p.Name] = secret
		}
	}
	body, _ := json.Marshal(bells)
	if string(body) == kept {
		return nil
	}
	return keep.SetSecret(doorbells, string(body))
}

// serveBell is the peers' GET /bell/{target}: target, and only target,
// fetches the secret this device's doorbell keeps for it, made the first
// time it asks.
func (b *Buddy) serveBell(w http.ResponseWriter, r *http.Request) {
	target := r.PathValue("target")
	if network.Caller(r) != target {
		notYours := &words.Word{Key: "bluetooth.not_your_bell", Args: words.Args{"device": target}}
		http.Error(w, notYours.Error(), http.StatusForbidden)
		return
	}
	fresh := bell{Device: target, Secret: make([]byte, 32)}
	rand.Read(fresh.Secret)
	// Of two asks at once, both get the secret kept first.
	err := b.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&fresh).Error
	var kept bell
	if err == nil {
		err = b.db.First(&kept, "device = ?", target).Error
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(kept.Secret)
}
