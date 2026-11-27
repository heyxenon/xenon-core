package screen

import (
	"maps"
	"slices"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"github.com/heyxenon/xenon/libxenon/network"
)

// Share says whether the person lets their other devices watch this screen.
// Turning it off ends every watch of it and stops the encoding at once.
func (s *Screen) Share(on bool) {
	s.mu.Lock()
	s.node.SetState(func(st *network.State) { st.Sharing = on })
	if !on {
		s.stopEncoding()
	}
	s.mu.Unlock()
	if !on {
		s.StopShowing()
	}
}

// StopShowing ends every watch of this screen. Sharing stays on, so a
// device may watch it again.
func (s *Screen) StopShowing() {
	s.mu.Lock()
	watchers := slices.Collect(maps.Keys(s.watchers))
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
