package screen

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"

	"github.com/heyxenon/xenon/libxenon/network"
)

// Routes is what the other devices call on this one for its screen.
func (s *Screen) Routes() http.Handler {
	routes := http.NewServeMux()
	routes.HandleFunc("POST /screen", s.serve)
	return routes
}

// serve is the peers' POST /screen: a watcher sends its WebRTC offer and gets
// the answer, then this device's screen goes to it until either ends.
func (s *Screen) serve(w http.ResponseWriter, r *http.Request) {
	var offer webrtc.SessionDescription
	if err := json.NewDecoder(r.Body).Decode(&offer); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !s.ask(r.Context(), network.Caller(r)) {
		http.Error(w, "It didn't share its screen.", http.StatusForbidden)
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

// ask has the app share this screen for watcher, if it doesn't yet, and
// waits for the person there to answer as long as the watcher waits, askWait.
func (s *Screen) ask(ctx context.Context, watcher string) bool {
	s.mu.Lock()
	if s.node.StateOf(s.node.Name).Sharing {
		s.mu.Unlock()
		return true
	}
	if s.answered == nil {
		s.answered = make(chan struct{})
		s.asking = 0
	}
	answered := s.answered
	s.asking++
	s.told("asked", map[string]string{"device": watcher})
	s.mu.Unlock()
	select {
	case <-answered:
		return s.node.StateOf(s.node.Name).Sharing
	case <-ctx.Done():
	case <-time.After(askWait):
	}
	s.giveUp(answered)
	return false
}

// giveUp stops waiting on the ask answered, and tells the app "unasked" once
// nobody waits on it any more, so it can take its question down.
func (s *Screen) giveUp(answered chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.answered != answered { // the app answered meanwhile
		return
	}
	if s.asking--; s.asking == 0 {
		s.answered = nil
		s.told("unasked", nil)
	}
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
	if s.idle != nil {
		s.idle.Stop()
	}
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
				if s.idle == nil {
					s.idle = time.AfterFunc(idleShare, s.unshare)
				} else {
					s.idle.Reset(idleShare)
				}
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

// unshare ends the share once nobody has watched it for idleShare, so a watcher
// that comes straight back, as one whose window turned, isn't asked again.
func (s *Screen) unshare() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.watchers) == 0 && s.node.StateOf(s.node.Name).Sharing {
		s.told("unshare", nil)
	}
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
