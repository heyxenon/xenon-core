// Package screen shares this device's screen with any number of watchers and
// watches other devices' screens: H.264 that the apps encode and decode, sent
// over WebRTC inside the network.
package screen

import (
	"net"
	"sync"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/cc"
	"github.com/pion/interceptor/pkg/gcc"
	"github.com/pion/interceptor/pkg/nack"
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
	// "unwatched" {"device":"s26"} says a screen this device watched has ended.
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
	return newScreen(node, conn, told, shown)
}

// newScreen is New on conn, a UDP port on node's address.
func newScreen(node *network.Node, conn net.PacketConn, told func(topic string, v any), shown func(device string, frame []byte)) (*Screen, error) {
	// The network's own address is the only way in: no local interfaces,
	// mDNS or STUN.
	var settings webrtc.SettingEngine
	settings.SetICEUDPMux(webrtc.NewICEUDPMux(nil, conn))
	settings.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	settings.SetICETimeouts(quietLimit, quietMore, keepAlive)
	// A resent packet comes after newer ones, or after its first copy, and
	// SRTP would drop it as a replay; the network already refuses replays.
	settings.DisableSRTPReplayProtection(true)
	track, err := webrtc.NewTrackLocalStaticSample(h264.RTPCodecCapability, "screen", node.Name)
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

// h264 is the one codec of every screen, both ways.
var h264 = webrtc.RTPCodecParameters{
	RTPCodecCapability: webrtc.RTPCodecCapability{
		MimeType:    webrtc.MimeTypeH264,
		ClockRate:   90000,
		SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
	},
	PayloadType: 102,
}

// newAPI is WebRTC with settings, which also estimates how much each
// watcher's connection carries, as Google's congestion control does from the
// watcher's reports of when each packet arrived.
func (s *Screen) newAPI(settings webrtc.SettingEngine) (*webrtc.API, error) {
	media := &webrtc.MediaEngine{}
	// H.264 without RTX: pion's congestion control sends only on each
	// stream's own SSRC, so it would drop every resend on an RTX one.
	if err := media.RegisterCodec(h264, webrtc.RTPCodecTypeVideo); err != nil {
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
	resend := webrtc.WithNackResponderOptions(nack.ResponderSize(packetsHeld))
	ask := webrtc.WithNackGeneratorOptions(nack.GeneratorInterval(nackGap), nack.GeneratorSize(packetsHeld))
	if err := webrtc.RegisterDefaultInterceptorsWithOptions(media, interceptors, resend, ask); err != nil {
		return nil, err
	}
	return webrtc.NewAPI(webrtc.WithSettingEngine(settings), webrtc.WithMediaEngine(media), webrtc.WithInterceptorRegistry(interceptors)), nil
}
