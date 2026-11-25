package screen

import (
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"github.com/heyxenon/xenon/libxenon/network"
)

// Share says whether this device's screen can be watched now, while the app
// captures it. Turning it off ends every watch of it.
func (s *Screen) Share(on bool) {
	s.mu.Lock()
	s.node.SetState(func(st *network.State) { st.Sharing = on })
	if s.answered != nil { // the app's answer to an ask
		close(s.answered)
		s.answered = nil
	}
	var watchers []*webrtc.PeerConnection
	if !on {
		for pc := range s.watchers {
			watchers = append(watchers, pc)
		}
	}
	s.mu.Unlock()
	for _, pc := range watchers {
		pc.Close()
	}
}

// Frame sends one encoded frame of this device's screen to every watcher:
// H.264 in Annex B, with SPS and PPS before each key frame. micros is when it
// was captured. The app calls it from one thread. A watcher that just left
// misses it and the others still get it, so nothing is for the app to hear.
func (s *Screen) Frame(frame []byte, micros int64) {
	took := time.Duration(micros-s.last) * time.Microsecond
	s.last = micros
	s.track.WriteSample(media.Sample{Data: frame, Duration: took})
}

// Close ends every watch of this screen and every screen this device watches.
func (s *Screen) Close() {
	s.mu.Lock()
	if s.idle != nil {
		s.idle.Stop()
	}
	var pcs []*webrtc.PeerConnection
	for pc := range s.watchers {
		pcs = append(pcs, pc)
	}
	for _, pc := range s.watching {
		pcs = append(pcs, pc)
	}
	s.mu.Unlock()
	for _, pc := range pcs {
		pc.Close()
	}
}
