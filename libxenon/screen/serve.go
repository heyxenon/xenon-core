package screen

import (
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"

	"github.com/heyxenon/xenon/libxenon/network"
)

// Routes adds to routes what the other devices call on this one for its
// screen.
func (s *Screen) Routes(routes *http.ServeMux) {
	routes.HandleFunc("POST /screen", s.serve)
}

// serve is the peers' POST /screen: a watcher sends its WebRTC offer and gets
// the answer, then this device's screen goes to it until either ends.
func (s *Screen) serve(w http.ResponseWriter, r *http.Request) {
	var offer webrtc.SessionDescription
	if err := json.NewDecoder(r.Body).Decode(&offer); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	pc, err := s.api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// The watcher says how large it shows the picture, so a phone doesn't
	// get a desktop's worth of pixels.
	size, _ := strconv.Atoi(r.URL.Query().Get("size"))
	if !s.count(pc, watcher{device: network.Caller(r), size: max(size, 0)}) {
		pc.Close()
		http.Error(w, "Screen sharing is off on "+s.node.Name+". Turn it on there.", http.StatusForbidden)
		return
	}
	answer, err := s.answer(pc, offer)
	if err != nil {
		pc.Close()
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(answer)
}

// count counts pc as a watcher until it fails or closes, if this device is
// sharing, and has the app encode while anyone watches. The app hears
// "encode" under the lock, so what it hears reaches it in order.
func (s *Screen) count(pc *webrtc.PeerConnection, w watcher) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.node.StateOf(s.node.Name).Sharing {
		return false
	}
	w.bitrate = startBitrate
	s.watchers[pc] = w
	s.tellWatchers()
	if s.idle != nil {
		s.idle.Stop()
	}
	s.tellEncoding()
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			s.uncount(pc)
		}
	})
	return true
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
		if len(s.watchers) == 0 {
			s.idle = time.AfterFunc(idleShare, s.stopIdleEncoding)
		}
	}
	s.mu.Unlock()
	pc.Close()
}

// tellWatchers tells the app which devices watch this screen now. The
// caller holds s.mu.
func (s *Screen) tellWatchers() {
	devices := []string{}
	for _, w := range s.watchers {
		if !slices.Contains(devices, w.device) {
			devices = append(devices, w.device)
		}
	}
	slices.Sort(devices)
	s.told("watchers", map[string][]string{"devices": devices})
}

// stopIdleEncoding stops the encoding if still nobody watches.
func (s *Screen) stopIdleEncoding() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.watchers) == 0 {
		s.stopEncoding()
	}
}

// stopEncoding tells the app to stop capturing and encoding, if it was
// told to start. The caller holds s.mu.
func (s *Screen) stopEncoding() {
	if s.idle != nil {
		s.idle.Stop()
	}
	if s.encoded.On {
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
			w.bitrate = bitrate
			s.watchers[pc] = w
			s.tellEncoding()
			return
		}
	}
}

// tellEncoding tells the app what to encode for the watchers now, when that
// changed enough to matter. The caller holds s.mu.
func (s *Screen) tellEncoding() {
	if len(s.watchers) == 0 {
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
	for _, w := range s.watchers {
		want.Bitrate = min(want.Bitrate, w.bitrate)
		want.Size = max(want.Size, w.size)
	}
	return want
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
