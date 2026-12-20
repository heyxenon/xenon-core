package screen

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/pion/webrtc/v4"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// Routes adds to routes what the other devices call on this one for its
// screen.
func (s *Screen) Routes(routes *http.ServeMux) {
	routes.HandleFunc("POST /screen", s.serve)
	routes.HandleFunc("POST /screen/stopped", s.stopped)
}

// serve is the peers' POST /screen: a watcher sends its WebRTC offer and gets
// the answer, then this device's screen goes to it until either ends.
func (s *Screen) serve(w http.ResponseWriter, r *http.Request) {
	if network.Store && s.node.StateOf(s.node.Name).Platform == network.MacOS {
		http.Error(w, "The store build of xenon doesn't show this Mac's screen.", http.StatusForbidden)
		return
	}
	var offer webrtc.SessionDescription
	if err := network.Decode(w, r, &offer); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	pc, err := s.shareAPI.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// The watcher says how large it shows the picture, so a phone doesn't
	// get a desktop's worth of pixels.
	size, _ := strconv.Atoi(r.URL.Query().Get("size"))
	s.count(pc, watcher{device: network.Caller(r), size: min(max(size, 0), largestSize)})
	answer, err := s.answer(pc, offer)
	if err != nil {
		pc.Close()
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(answer)
}

// stopped is the peers' POST /screen/stopped: the device this one watches
// ended the watch for the reason in the body, as when it couldn't capture.
func (s *Screen) stopped(w http.ResponseWriter, r *http.Request) {
	device := network.Caller(r)
	why, _ := io.ReadAll(io.LimitReader(r.Body, 1000))
	s.mu.Lock()
	watched := s.watching[device]
	s.mu.Unlock()
	if watched != nil {
		s.unwatched(device, watched, &words.Word{Key: "watching.not_shared", Args: words.Args{"device": s.node.Label(device), "why": string(why)}})
	}
}
