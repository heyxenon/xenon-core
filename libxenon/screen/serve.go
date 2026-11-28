package screen

import (
	"encoding/json"
	"net/http"
	"strconv"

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
	s.count(pc, watcher{device: network.Caller(r), size: max(size, 0)})
	answer, err := s.answer(pc, offer)
	if err != nil {
		pc.Close()
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(answer)
}
