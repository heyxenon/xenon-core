package screen

import (
	"context"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// StopShowing ends every watch of this screen, as the person at it asks, or
// with why when the app couldn't capture it; a device may watch it again.
func (s *Screen) StopShowing(why string) {
	s.unwatchOwn()
	s.mu.Lock()
	watchers := maps.Clone(s.watchers)
	s.mu.Unlock()
	for pc, w := range watchers {
		if why == "" {
			pc.Close()
		} else {
			go s.stopWith(pc, w.device, why)
		}
	}
}

// stopWith tells the watching device why before it ends the watch, so that
// device doesn't take the end for a stop.
func (s *Screen) stopWith(pc *webrtc.PeerConnection, device, why string) {
	defer pc.Close()
	ctx, cancel := context.WithTimeout(context.Background(), stopWait)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", s.node.URL(device, "/screen/stopped"), strings.NewReader(why))
	if resp, err := s.node.HTTPClient().Do(req); err == nil {
		resp.Body.Close()
	}
}

// Frame sends one encoded frame of this device's screen to every watcher:
// H.264 in Annex B, with SPS and PPS before each key frame. micros is when it
// was captured. The app calls it from one thread. A watcher that just left
// misses it and the others still get it, so nothing is for the app to hear.
func (s *Screen) Frame(frame []byte, micros int64) {
	took := time.Duration(micros-s.last) * time.Microsecond
	s.last = micros
	_ = s.track.WriteSample(media.Sample{Data: frame, Duration: took})
	s.mu.Lock()
	own := s.own
	s.mu.Unlock()
	if own != nil {
		own.came(frame)
	}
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
	for _, w := range s.watching {
		pcs = append(pcs, w.pc)
	}
	s.mu.Unlock()
	for _, pc := range pcs {
		pc.Close()
	}
}

// count counts pc as a watcher until it fails or closes, and has the app
// capture and encode while anyone watches. The app hears "encode" under the
// lock, so what it hears reaches it in order.
func (s *Screen) count(pc *webrtc.PeerConnection, w watcher) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w.bitrate = startBitrate
	s.watchers[pc] = w
	s.tellWatchers()
	if s.idle != nil {
		s.idle.Stop()
	}
	s.tellEncoding()
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		switch state {
		case webrtc.PeerConnectionStateConnected:
			// A still screen sends no frames, so without one the new watcher
			// would see nothing until the screen changed.
			s.told("keyframe", nil)
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			s.uncount(pc)
		}
	})
}

// uncount stops counting pc as a watcher. Once nobody watches, the encoding
// stops after idleShare, so a watcher that comes straight back, as one whose
// window turned, doesn't make the app capture again: on Android that asks
// the person each time.
func (s *Screen) uncount(pc *webrtc.PeerConnection) {
	s.mu.Lock()
	if _, ok := s.watchers[pc]; ok {
		delete(s.watchers, pc)
		s.tellWatchers()
		s.tellEncoding()
		if !s.watched() {
			s.idle = time.AfterFunc(idleShare, s.stopIdleEncoding)
		}
	}
	s.mu.Unlock()
	pc.Close()
}

// tellWatchers tells the app which devices watch this screen now, by the
// labels people know them by. The caller holds s.mu.
func (s *Screen) tellWatchers() {
	devices := make([]string, 0, len(s.watchers))
	for _, w := range s.watchers {
		devices = append(devices, s.node.Label(w.device))
	}
	slices.Sort(devices)
	devices = slices.Compact(devices)
	s.told("watchers", map[string][]string{"devices": devices})
}

// stopIdleEncoding tells the app to stop capturing and encoding if still
// nobody watches and it was told to start.
func (s *Screen) stopIdleEncoding() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.watched() && s.encoded.On {
		s.encoded = encoding{}
		s.told("encode", s.encoded)
	}
}

// estimated keeps a new estimate of what the watcher on the connection with
// id carries, and tunes the app's encoder to it.
func (s *Screen) estimated(id string, bitrate int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for pc, w := range s.watchers {
		if pc.ID() == id {
			// pion's estimate after a loss can fall below the minimum it was given.
			w.bitrate = max(bitrate, minBitrate)
			s.watchers[pc] = w
			s.tellEncoding()
			return
		}
	}
}

// tellEncoding tells the app what to encode for the watchers now, when that
// changed enough to matter. The caller holds s.mu.
func (s *Screen) tellEncoding() {
	if !s.watched() {
		return // the encoding stops after idleShare
	}
	want := s.wanted()
	if !s.encoded.On || want.Size != s.encoded.Size || !near(want.Bitrate, s.encoded.Bitrate) {
		s.encoded = want
		s.told("encode", want)
	}
}

// wanted is what to encode for the watchers: one encoder feeds them all, so
// it aims at the bitrate the slowest connection carries and the largest
// picture any watcher shows.
func (s *Screen) wanted() encoding {
	want := encoding{On: true, Bitrate: maxBitrate}
	if s.own != nil {
		want.Bitrate = startBitrate // its own watch crosses no network, so it isn't measured
	}
	for _, w := range s.watchers {
		want.Bitrate = min(want.Bitrate, w.bitrate)
		want.Size = max(want.Size, w.size)
	}
	return want
}

// watched says whether anyone watches this screen, this device included.
// The caller holds s.mu.
func (s *Screen) watched() bool {
	return len(s.watchers) > 0 || s.own != nil
}

// near reports whether bitrates a and b are within bitrateStep of each
// other, so the app isn't told of every small swing.
func near(a, b int) bool {
	return math.Abs(float64(a-b)) < bitrateStep*float64(max(a, b))
}

// answer takes the watcher's offer and makes the answer that sends it this
// device's screen.
func (s *Screen) answer(pc *webrtc.PeerConnection, offer webrtc.SessionDescription) (*webrtc.SessionDescription, error) {
	sender, err := pc.AddTrack(s.track)
	if err != nil {
		return nil, err
	}
	go s.keyFrames(sender)
	if err := pc.SetRemoteDescription(offer); err != nil {
		return nil, err
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return nil, err
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		return nil, err
	}
	<-gathered
	return pc.LocalDescription(), nil
}

// keyFrames asks the app for a key frame whenever a watcher lost the picture,
// until the watcher goes.
//
// A lost packet is mended in two steps. First the watcher asks for it again
// (NACK) and pion resends it from its buffer by itself, inside ReadRTCP; that
// is also why RTCP must be read here at all. Only when a frame still couldn't
// be completed does the watcher send a picture loss, and the app has to start
// a fresh picture.
//
// A key frame is many times a delta's size, and a watcher still losing
// packets asks on every frame, so its asks reach the app at most once every
// keyFrameGap: the first at once, the ones after it as one at the end of the wait.
func (s *Screen) keyFrames(sender *webrtc.RTPSender) {
	wanted := make(chan struct{}, 1)
	defer close(wanted)
	go func() {
		for range wanted {
			s.told("keyframe", nil)
			time.Sleep(keyFrameGap)
		}
	}()
	for {
		// Waits for the watcher's next RTCP, which comes every second or so
		// and at once on a loss; fails once the connection is closed.
		packets, _, err := sender.ReadRTCP()
		if err != nil {
			return
		}
		for _, p := range packets {
			switch p.(type) {
			// The watcher lost the picture (FIR is the older way to say so):
			// what it has can't be built on, so the next frame must be whole.
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				select {
				case wanted <- struct{}{}:
				default: // one is already waiting
				}
			}
			// The rest, such as reports and NACKs, pion has already handled.
		}
	}
}
