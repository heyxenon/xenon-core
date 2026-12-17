package bind

import (
	"sync"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/network"
)

// presenceSettle is how long a device stays online or away before plugins
// hear that it came or went, so one that drops and comes straight back
// sets nothing off.
const presenceSettle = 30 * time.Second

// presence follows which of the person's devices are online, for the
// plugins' presence trigger.
type presence struct {
	x       *Xenon
	mu      sync.Mutex
	online  map[string]bool        // as the peers were last told; nil before the first time, which is how things are
	waiting map[string]*time.Timer // by device, a change that hasn't settled yet
}

// heard takes the peers as the network tells them now.
func (s *presence) heard(peers []network.Peer) {
	online := map[string]bool{}
	for _, peer := range peers {
		if peer.Online {
			online[peer.Name] = true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	was := s.online
	s.online = online
	if was == nil {
		return
	}
	for device := range online {
		if !was[device] {
			s.changed(device, true)
		}
	}
	for device := range was {
		if !online[device] {
			s.changed(device, false)
		}
	}
}

// changed waits presenceSettle before the plugins hear that device came or
// went; a change back before then cancels both.
func (s *presence) changed(device string, came bool) {
	if pending := s.waiting[device]; pending != nil {
		pending.Stop()
		delete(s.waiting, device)
		return
	}
	if s.waiting == nil {
		s.waiting = map[string]*time.Timer{}
	}
	s.waiting[device] = time.AfterFunc(presenceSettle, func() {
		s.mu.Lock()
		delete(s.waiting, device)
		s.mu.Unlock()
		s.x.heardPresence(device, came)
	})
}
