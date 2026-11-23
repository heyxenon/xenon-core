package screen

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"github.com/heyxenon/xenon/libxenon/network"
)

// Share says whether this device's screen can be watched now, while the app
// captures it. Turning it off ends every watch of it.
func (s *Screen) Share(on bool) {
	s.mu.Lock()
	s.node.SetState(func(st *network.State) { st.Sharing = on })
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
// was captured. The app calls it from one thread.
func (s *Screen) Frame(frame []byte, micros int64) error {
	took := time.Duration(micros-s.last) * time.Microsecond
	s.last = micros
	return s.track.WriteSample(media.Sample{Data: frame, Duration: took})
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
	if !s.count(pc) {
		pc.Close()
		http.Error(w, "This device isn't sharing its screen.", http.StatusNotFound)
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
// sharing, and has the app encode while anyone watches. The app hears "encode"
// under the lock, so on and off reach it in order.
func (s *Screen) count(pc *webrtc.PeerConnection) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.node.StateOf(s.node.Name).Sharing {
		return false
	}
	s.watchers[pc] = true
	if len(s.watchers) == 1 {
		s.told("encode", map[string]bool{"on": true})
	}
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state != webrtc.PeerConnectionStateFailed && state != webrtc.PeerConnectionStateClosed {
			return
		}
		s.mu.Lock()
		if s.watchers[pc] {
			delete(s.watchers, pc)
			if len(s.watchers) == 0 {
				s.told("encode", map[string]bool{"on": false})
			}
		}
		s.mu.Unlock()
		pc.Close()
	})
	return true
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
func (s *Screen) keyFrames(sender *webrtc.RTPSender) {
	for {
		packets, _, err := sender.ReadRTCP()
		if err != nil {
			return
		}
		for _, p := range packets {
			switch p.(type) {
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				s.told("keyframe", nil)
			}
		}
	}
}
