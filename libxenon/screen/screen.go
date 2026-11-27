// Package screen shares this device's screen with any number of watchers and
// watches other devices' screens: H.264 that the apps encode and decode, sent
// over WebRTC inside the network.
package screen

import (
	"sync"
	"time"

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
	// told is Go telling the app something, from this package to the app's
	// Host.Event: "encode" {"on":true} starts or stops its encoder as the
	// first watcher comes and the last goes, "keyframe" asks it for a whole
	// picture after a watcher lost one, "asked" {"device":"mac"} asks it to
	// share this screen for that watcher, "unasked" takes that back once no
	// watcher waits for the answer any more, "unshare" ends a share once nobody
	// watches, and "unwatched" {"device":"s26"} says
	// a screen this device watched has ended.
	told func(topic string, v any)
	// shown is each frame of a screen this device watches, from the network
	// to the app's decoder (Host.Frame): H.264 for it to draw, from one
	// goroutine per watched device.
	shown func(device string, frame []byte)

	mu       sync.Mutex
	watchers map[*webrtc.PeerConnection]bool   // connections watching this device
	watching map[string]*webrtc.PeerConnection // this device watching others, by name
	answered chan struct{}                     // closed when the app answers an ask; nil while none waits
	asking   int                               // watchers waiting on answered
	idle     *time.Timer                       // unshares after idleShare with nobody watching; nil until one leaves
}

// New is node's screen; told and shown are how it reaches the app (see
// Screen).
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
