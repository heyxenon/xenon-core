package screen

import "time"

// The waits and sizes screen sharing is tuned by.
const (
	// askWait is how long a watcher waits for a screen: for the device to
	// answer, and for its person to share when asked. The device asked waits
	// as long.
	askWait = 20 * time.Second

	// idleShare is how long a share stays on after its last watcher left, so
	// one that comes straight back, as one whose window turned, isn't asked
	// again.
	idleShare = 10 * time.Second

	// keyFrameGap is how often at most a watcher's asks for a key frame reach
	// the app: a key frame is many times a delta's size.
	keyFrameGap = 500 * time.Millisecond

	// frameWait and packetsHeld: a frame waits for a lost packet at most
	// frameWait of newer frames, in a buffer of packetsHeld (about 5 MB), so a
	// lost packet costs a key frame, not the picture.
	frameWait   = 200 * time.Millisecond
	packetsHeld = 4096
)
