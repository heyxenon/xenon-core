package screen

import "time"

// The waits and sizes screen sharing is tuned by.
const (
	// answerWait is how long a watcher waits for the device it watches to
	// answer.
	answerWait = 20 * time.Second

	// stopWait is how long a sharer waits for a watcher to hear why its
	// watch ended.
	stopWait = 5 * time.Second

	// keyFrameGap is how often at most a watcher's asks for a key frame reach
	// the app: a key frame is many times a delta's size.
	keyFrameGap = 500 * time.Millisecond

	// askAgain is how long a watcher waits for the key frame it asked for
	// before asking again.
	askAgain = time.Second

	// frameWait and packetsHeld: a frame waits for a lost packet at most
	// frameWait of newer frames, long enough for its resend over Wi-Fi behind
	// a paced key frame, in a buffer of packetsHeld (about 5 MB), which the
	// sharer keeps as long to resend from, so a lost packet costs a key
	// frame, not the picture.
	frameWait   = time.Second
	packetsHeld = 4096

	// nackGap is how often a watcher asks again for the packets it misses.
	nackGap = 20 * time.Millisecond

	// pictureWait is how long Picture waits for a key frame: the sharer's
	// encoder answers in a frame or two, and sends one every 2 s anyway.
	pictureWait = 3 * time.Second

	// stillWait is how long a watcher waits for a packet after a frame
	// before showing it as a still screen's last.
	stillWait = 50 * time.Millisecond

	// startBitrate, minBitrate and maxBitrate bound what the app's encoder
	// aims for, in bits a second, as each watcher's connection is measured.
	startBitrate = 8_000_000
	minBitrate   = 500_000
	maxBitrate   = 20_000_000

	// bitrateStep is how much, as a fraction, the bitrate must change before
	// the app is told.
	bitrateStep = 0.1

	// quietLimit and quietMore: a device not heard from for both together has
	// dropped off, as when its app was killed, and its watch ends, rather than
	// after WebRTC's own 30 s; keepAlive keeps a quiet but live one heard.
	quietLimit = 3 * time.Second
	quietMore  = 5 * time.Second
	keepAlive  = time.Second

	// largestSize is the longest side a watcher may ask for, in pixels: 8K's.
	largestSize = 7680
)

// idleShare is how long the app keeps capturing after the last watcher left,
// so one that comes straight back, as one whose window turned, isn't asked
// again by Android's capture prompt. A test shortens it.
var idleShare = 10 * time.Second
