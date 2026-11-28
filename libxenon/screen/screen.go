// Package screen shares this device's screen with any number of watchers and
// watches other devices' screens: H.264 that the apps encode and decode, sent
// over WebRTC inside the network.
package screen

import (
	"sync"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/cc"
	"github.com/pion/interceptor/pkg/gcc"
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
	// Host.Event: "encode" {"on":true,"bitrate":8000000,"size":1920} starts,
	// tunes or stops its capture and encoder as watchers come and go and the
	// network allows,
	// "keyframe" asks it for a whole picture after a watcher lost one,
	// "watchers" {"devices":["mac"]} says who watches this screen now, and
	// "unwatched" {"device":"s26"} says a screen this device watched has
	// ended, with "error" when s26 stopped answering.
	told func(topic string, v any)
	// shown is each frame of a screen this device watches, from the network
	// to the app's decoder (Host.Frame): H.264 for it to draw, from one
	// goroutine per watched device.
	shown func(device string, frame []byte)

	mu       sync.Mutex
	watchers map[*webrtc.PeerConnection]watcher // connections watching this device
	watching map[string]*webrtc.PeerConnection  // this device watching others, by name
	encoded  encoding                           // what the app was last told to encode
	idle     *time.Timer                        // stops the encoding idleShare after the last watcher left; nil until one leaves
}

// encoding is what the app is told to encode.
type encoding struct {
	On      bool `json:"on"`
	Bitrate int  `json:"bitrate,omitempty"` // bits a second to aim for
	Size    int  `json:"size,omitempty"`    // the long side of the largest picture a watcher shows, in pixels; 0 if none said
}

// watcher is a device watching this screen.
type watcher struct {
	device  string
	size    int // the long side of the largest picture it shows, in pixels; 0 if it didn't say
	bitrate int // what its connection is estimated to carry, in bits a second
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
	settings.SetICETimeouts(quietLimit, quietMore, keepAlive)
	h264 := webrtc.RTPCodecCapability{
		MimeType:    webrtc.MimeTypeH264,
		ClockRate:   90000,
		SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
	}
	track, err := webrtc.NewTrackLocalStaticSample(h264, "screen", node.Name)
	if err != nil {
		return nil, err
	}
	s := &Screen{
		node:     node,
		track:    track,
		told:     told,
		shown:    shown,
		watchers: map[*webrtc.PeerConnection]watcher{},
		watching: map[string]*webrtc.PeerConnection{},
	}
	if s.api, err = s.newAPI(settings); err != nil {
		return nil, err
	}
	return s, nil
}

// newAPI is WebRTC with settings, which also estimates how much each
// watcher's connection carries, as Google's congestion control does from the
// watcher's reports of when each packet arrived.
func (s *Screen) newAPI(settings webrtc.SettingEngine) (*webrtc.API, error) {
	media := &webrtc.MediaEngine{}
	if err := media.RegisterDefaultCodecs(); err != nil {
		return nil, err
	}
	interceptors := &interceptor.Registry{}
	congestion, err := cc.NewInterceptor(func() (cc.BandwidthEstimator, error) {
		return gcc.NewSendSideBWE(
			gcc.SendSideBWEInitialBitrate(startBitrate),
			gcc.SendSideBWEMinBitrate(minBitrate),
			gcc.SendSideBWEMaxBitrate(maxBitrate),
			// The app's encoder follows the estimate, so packets go out as
			// they come rather than wait in a pacer's queue.
			gcc.SendSideBWEPacer(gcc.NewNoOpPacer()),
		)
	})
	if err != nil {
		return nil, err
	}
	congestion.OnNewPeerConnection(func(id string, estimator cc.BandwidthEstimator) {
		estimator.OnTargetBitrateChange(func(bitrate int) { s.estimated(id, bitrate) })
	})
	interceptors.Add(congestion)
	if err := webrtc.ConfigureTWCCHeaderExtensionSender(media, interceptors); err != nil {
		return nil, err
	}
	if err := webrtc.RegisterDefaultInterceptors(media, interceptors); err != nil {
		return nil, err
	}
	return webrtc.NewAPI(webrtc.WithSettingEngine(settings), webrtc.WithMediaEngine(media), webrtc.WithInterceptorRegistry(interceptors)), nil
}
