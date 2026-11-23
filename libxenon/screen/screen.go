// Package screen shares this device's screen with any number of watchers and
// watches other devices' screens: H.264 that the apps encode and decode, sent
// over WebRTC inside the network.
package screen

import (
	"net/http"
	"sync"

	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"

	"github.com/heyxenon/xenon/libxenon/network"
)

// Screen is this device's screen sharing and watching.
type Screen struct {
	node  *network.Node
	api   *webrtc.API
	track *webrtc.TrackLocalStaticSample // this device's screen, as the app encodes it
	last  int64                          // when the last frame was captured, in microseconds
	told  func(topic string, v any)
	shown func(device string, frame []byte)

	mu       sync.Mutex
	watchers map[*webrtc.PeerConnection]bool   // connections watching this device
	watching map[string]*webrtc.PeerConnection // this device watching others, by name
}

// New is node's screen. told asks the app to "encode" (start or stop) and for
// a "keyframe", and tells it when a watch was "unwatched"; shown gets each
// frame of a watched device, from one goroutine per device.
func New(node *network.Node, told func(topic string, v any), shown func(device string, frame []byte)) (*Screen, error) {
	conn, err := node.ListenPacket()
	if err != nil {
		return nil, err
	}
	// The network's own address is the only way in: no local interfaces,
	// mDNS or STUN.
	var settings webrtc.SettingEngine
	settings.SetICEUDPMux(webrtc.NewICEUDPMux(nil, conn))
	settings.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	h264 := webrtc.RTPCodecCapability{
		MimeType:    webrtc.MimeTypeH264,
		ClockRate:   90000,
		SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
	}
	track, err := webrtc.NewTrackLocalStaticSample(h264, "screen", node.Name)
	if err != nil {
		return nil, err
	}
	return &Screen{
		node:     node,
		api:      webrtc.NewAPI(webrtc.WithSettingEngine(settings)),
		track:    track,
		told:     told,
		shown:    shown,
		watchers: map[*webrtc.PeerConnection]bool{},
		watching: map[string]*webrtc.PeerConnection{},
	}, nil
}

// Routes is what the other devices call on this one for its screen.
func (s *Screen) Routes() http.Handler {
	routes := http.NewServeMux()
	routes.HandleFunc("POST /screen", s.serve)
	return routes
}
