package bind

import (
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/network"
	"github.com/heyxenon/xenon-core/libxenon/thinking/lend"
)

// usageDevices remembers the devices the last peer list had, to count those that join or leave.
type usageDevices struct {
	mu   sync.Mutex
	seen []string // nil until the first list
}

// thinkerPlace is where the chosen model runs, as a count: here, another
// device answering, or another device's model borrowed.
func thinkerPlace(who whoAnswers) string {
	_, borrowed := lend.DeviceOf(who.Provider)
	switch {
	case who.ThinkOn != "":
		return "other"
	case borrowed:
		return "borrowed"
	}
	return "here"
}

// countPeers counts devices that joined or left, and once a day the make-up of the network.
func (x *Xenon) countPeers(peers []network.Peer) {
	joined, left := x.diffPeers(peers)
	if !x.usage.Sharing() {
		return
	}
	counts := networkCounts(x.usage.Kind(), peers)
	for _, p := range joined {
		event := peerCounts(p)
		maps.Copy(event, counts)
		x.usage.Count("device_joined", event)
	}
	for range left {
		x.usage.Count("device_left", counts)
	}
	if len(peers) > 0 && x.usage.Daily(time.Now()) {
		snapshot := maps.Clone(counts)
		snapshot["thinker_platform"] = x.thinkerPlatform(peers)
		x.usage.Count("network_snapshot", snapshot)
	}
}

// diffPeers is who joined and who left since the last list; the first list only says who is there.
// Identity is by name because a device's name is all a peer list holds that stays the same.
func (x *Xenon) diffPeers(peers []network.Peer) (joined []network.Peer, left []string) {
	names := make([]string, len(peers))
	for i, p := range peers {
		names[i] = p.Name
	}
	x.usageDevices.mu.Lock()
	before := x.usageDevices.seen
	x.usageDevices.seen = names
	x.usageDevices.mu.Unlock()
	if before == nil {
		return nil, nil
	}
	for _, p := range peers {
		if !slices.Contains(before, p.Name) {
			joined = append(joined, p)
		}
	}
	for _, name := range before {
		if !slices.Contains(names, name) {
			left = append(left, name)
		}
	}
	return joined, left
}

// thinkerPlatform is the platform of the device that answers chats, or "none".
func (x *Xenon) thinkerPlatform(peers []network.Peer) string {
	x.mu.Lock()
	answerer, hasAgent := x.answerer, x.agent != nil
	x.mu.Unlock()
	if answerer == "" || answerer == x.deviceName() {
		if hasAgent {
			return x.usage.Platform()
		}
		return "none"
	}
	if i := slices.IndexFunc(peers, func(p network.Peer) bool { return p.Name == answerer }); i >= 0 {
		return string(peers[i].State.Platform)
	}
	return "none"
}

func peerCounts(p network.Peer) map[string]any {
	return map[string]any{"peer_kind": countedKind(p.State.Kind), "peer_platform": string(p.State.Platform)}
}

// networkCounts is how many devices of each kind are on the network, this one included.
func networkCounts(own string, peers []network.Peer) map[string]any {
	kinds := []string{countedKind(network.Kind(own))}
	for _, p := range peers {
		kinds = append(kinds, countedKind(p.State.Kind))
	}
	counts := map[string]int{}
	for _, k := range kinds {
		counts[k]++
	}
	return map[string]any{"devices": len(kinds), "phones": counts["phone"], "computers": counts["computer"], "tvs": counts["tv"], "watches": counts["watch"]}
}

// countedKind folds the kinds into the four counts are made of.
func countedKind(k network.Kind) string {
	switch k {
	case network.Phone, network.Tablet:
		return "phone"
	case network.TV:
		return "tv"
	case network.Watch:
		return "watch"
	}
	return "computer"
}
