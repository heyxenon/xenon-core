package bind

import (
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/heyxenon/xenon/libxenon/network"
)

// usageDevices remembers the devices the last peer list had, to count those that join or leave.
type usageDevices struct {
	mu   sync.Mutex
	seen []string // nil until the first list, which only says who is there
}

// thinkerPlace is where the chosen model runs, as a count: here or another device.
func thinkerPlace(who whoAnswers) string {
	if who.ThinkOn == "" {
		return "here"
	}
	return "other"
}

// countPeers counts devices that joined or left, and once a day the make-up of the network.
func (x *Xenon) countPeers(peers []network.Peer) {
	names := make([]string, len(peers))
	for i, p := range peers {
		names[i] = p.Name
	}
	x.usageDevices.mu.Lock()
	before := x.usageDevices.seen
	x.usageDevices.seen = names
	x.usageDevices.mu.Unlock()
	if before != nil {
		for _, p := range peers {
			if !slices.Contains(before, p.Name) {
				x.usage.Count("device_joined", with2(peerCounts(p), networkCounts(x.usage.Kind(), peers)))
			}
		}
		for _, name := range before {
			if !slices.Contains(names, name) {
				x.usage.Count("device_left", networkCounts(x.usage.Kind(), peers))
			}
		}
	}
	if len(peers) > 0 && x.usage.Daily(time.Now()) {
		x.usage.Count("network_snapshot", with2(networkCounts(x.usage.Kind(), peers), map[string]any{"thinker_platform": x.thinkerPlatform(peers)}))
	}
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
	count := func(kind string) int {
		return len(kinds) - len(slices.DeleteFunc(slices.Clone(kinds), func(k string) bool { return k == kind }))
	}
	return map[string]any{"devices": len(kinds), "phones": count("phone"), "computers": count("computer"), "tvs": count("tv"), "watches": count("watch")}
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

func with2(a, b map[string]any) map[string]any {
	maps.Copy(a, b)
	return a
}
