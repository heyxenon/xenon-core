package screen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/pion/webrtc/v4/pkg/media/samplebuilder"

	"github.com/heyxenon/xenon/libxenon/internal/words"
)

// watch is this device watching another's screen.
type watch struct {
	pc    *webrtc.PeerConnection
	shown chan struct{} // closed at its first frame
	ended chan struct{} // closed once it ends, after why is set
	why   error         // why it ended, or nil when the device stopped showing
	end   sync.Once
	// askKey asks the screen for a key frame; set before shown closes.
	askKey  func() error
	showing sync.Once // closes shown

	mu      sync.Mutex
	key     []byte        // the newest key frame, for Picture
	keyCame chan struct{} // closed, and replaced, at each key frame
}

// Watch starts watching device's screen, replacing an earlier watch of it:
// each frame goes to the app until Unwatch, device stops sharing, or either
// drops off the network; then the app is told "unwatched", also when Watch
// itself fails. size is the long side of the largest picture this device
// shows, in pixels, or 0 to leave it to device.
func (s *Screen) Watch(ctx context.Context, device string, size int) error {
	_, err := s.watch(ctx, device, size)
	return err
}

// WatchShown is Watch that returns only once device's screen shows here, or
// with why the watch ended before it did.
func (s *Screen) WatchShown(ctx context.Context, device string, size int) error {
	if device == s.node.Name {
		return s.watchOwn(ctx)
	}
	w, err := s.watch(ctx, device, size)
	if err != nil {
		return err
	}
	select {
	case <-w.shown:
		return nil
	case <-w.ended:
		if w.why != nil {
			return w.why
		}
		return &words.Word{Key: "watching.ended", Args: words.Args{"device": s.node.Label(device)}}
	case <-ctx.Done():
		return ctx.Err()
	}
}

// watch is Watch, returning the watch it opened.
func (s *Screen) watch(ctx context.Context, device string, size int) (*watch, error) {
	pc, err := s.watchAPI.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return nil, err
	}
	recvonly := webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, recvonly); err != nil {
		pc.Close()
		return nil, err
	}
	w := &watch{pc: pc, shown: make(chan struct{}), ended: make(chan struct{}), keyCame: make(chan struct{})}
	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) { s.receive(device, w, track) })
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		switch state {
		case webrtc.PeerConnectionStateFailed: // nothing came from device for seconds
			s.unwatched(device, w, &words.Word{Key: "watching.not_answering", Args: words.Args{"device": s.node.Label(device)}})
		case webrtc.PeerConnectionStateClosed:
			s.unwatched(device, w, nil)
		}
	})
	s.mu.Lock()
	old := s.watching[device]
	s.watching[device] = w
	s.mu.Unlock()
	if old != nil {
		old.pc.Close()
	}
	if err := s.offer(ctx, device, size, pc); err != nil {
		w.finish(err)
		pc.Close()
		if w.why != nil {
			return nil, w.why // the reason device gave, if it came first
		}
		return nil, err
	}
	return w, nil
}

// finish ends w with why, unless it ended already.
func (w *watch) finish(why error) {
	w.end.Do(func() {
		w.why = why
		close(w.ended)
	})
}

// Unwatch stops watching device's screen.
func (s *Screen) Unwatch(device string) {
	if device == s.node.Name {
		s.unwatchOwn()
		return
	}
	s.mu.Lock()
	w := s.watching[device]
	s.mu.Unlock()
	if w != nil {
		w.pc.Close()
	}
}

// offer sends device the offer to watch its screen at up to size and takes
// its answer.
func (s *Screen) offer(ctx context.Context, device string, size int, pc *webrtc.PeerConnection) error {
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		return err
	}
	<-gathered
	ctx, cancel := context.WithTimeout(ctx, answerWait)
	defer cancel()
	body, _ := json.Marshal(pc.LocalDescription())
	path := "/screen"
	if size > 0 {
		path += "?size=" + strconv.Itoa(size)
	}
	req, _ := http.NewRequestWithContext(ctx, "POST", s.node.URL(device, path), bytes.NewReader(body))
	resp, err := s.node.HTTPClient().Do(req)
	if errors.Is(err, context.DeadlineExceeded) {
		return &words.Word{Key: "watching.not_answering", Args: words.Args{"device": s.node.Label(device)}}
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		said, _ := io.ReadAll(resp.Body)
		return errors.New(string(bytes.TrimSpace(said)))
	}
	var answer webrtc.SessionDescription
	if err := json.NewDecoder(resp.Body).Decode(&answer); err != nil {
		return err
	}
	return pc.SetRemoteDescription(answer)
}

// receive hands each whole frame of track to the app until the watch ends. It
// asks for a key frame at the start and whenever picture says, so the picture
// recovers.
func (s *Screen) receive(device string, w *watch, track *webrtc.TrackRemote) {
	pc := w.pc
	lost := []rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: uint32(track.SSRC())}}
	w.askKey = func() error { return pc.WriteRTCP(lost) }
	pc.WriteRTCP(lost)
	picture := picture{asked: time.Now()}
	frames := newFrames(track.Codec().ClockRate)
	for {
		packet, _, err := track.ReadRTP()
		var timeout net.Error
		switch {
		case errors.As(err, &timeout) && timeout.Timeout():
			frames.pause()
		case err != nil:
			return
		default:
			frames.push(packet)
		}
		for frame := frames.Pop(); frame != nil; frame = frames.Pop() {
			draw, ask := picture.take(frame, time.Now())
			if ask {
				pc.WriteRTCP(lost)
			}
			if !draw {
				continue
			}
			s.shown(device, frame.Data)
			w.came(frame.Data)
		}
		track.SetReadDeadline(frames.pauseAt())
	}
}

// picture follows a watched screen's frames: which can be drawn, and when to
// ask for a key frame. It asks after a loss, and again only after askAgain: a
// key frame paced over a slow link takes a while to come, and the frames that
// can't be drawn meanwhile aren't new losses.
type picture struct {
	chain chain
	asked time.Time // when it last asked for a key frame
}

// take says whether frame, come at now, can be drawn, and whether to ask for
// a key frame.
func (p *picture) take(frame *media.Sample, now time.Time) (draw, ask bool) {
	if p.chain.drawable(frame) {
		return true, false
	}
	if now.Sub(p.asked) < askAgain {
		return false, false
	}
	p.asked = now
	return false, true
}

// frames rebuilds a watched screen's frames from its packets, in order and
// with lost ones resent, and lets each frame out as soon as it is whole.
type frames struct {
	*samplebuilder.SampleBuilder
	newest *rtp.Packet // the newest packet in; nil before the first
	ended  time.Time   // when the newest packet came, if it ends a frame
}

func newFrames(clockRate uint32) *frames {
	return &frames{SampleBuilder: samplebuilder.New(packetsHeld, &codecs.H264Packet{}, clockRate,
		samplebuilder.WithMaxTimeDelay(frameWait), samplebuilder.WithRTPHeaders(true))}
}

// push adds packet.
func (f *frames) push(packet *rtp.Packet) {
	if f.newest == nil || int16(packet.SequenceNumber-f.newest.SequenceNumber) > 0 {
		f.newest, f.ended = packet, time.Time{}
		if packet.Marker {
			f.ended = time.Now()
		}
	}
	f.Push(packet)
}

// pauseAt is when to let the newest frame out if no packet follows it, or
// zero while none waits.
func (f *frames) pauseAt() time.Time {
	if f.ended.IsZero() {
		return time.Time{}
	}
	return f.ended.Add(stillWait)
}

// pause lets the newest frame out though no packet followed it, as on a still
// screen: the sample builder lets a frame out only once a packet after it is
// in, so an empty stand-in for the next one goes in, and the real one takes
// its place if it comes. Only after stillWait, as a stand-in from the start
// would take the place of a next packet that was lost, and its resend with it.
func (f *frames) pause() {
	if f.ended.IsZero() {
		return
	}
	f.ended = time.Time{}
	f.Push(&rtp.Packet{Header: rtp.Header{SequenceNumber: f.newest.SequenceNumber + 1, Timestamp: f.newest.Timestamp + 1}})
}

// chain follows a watched screen's frames as they come. A frame after a lost
// one says what changed since a picture this device doesn't have, and the app
// would draw it as noise, so until a whole key frame comes, the picture holds.
type chain struct {
	next   uint16 // the packet the next frame starts with, if none went missing
	intact bool   // every frame since the last key frame came
}

// drawable says whether frame can be drawn on the frames before it. A frame
// lost whole leaves no trace but the gap in packet numbers, and a key frame
// that lost its first packets lost its SPS, which every app sends first.
func (c *chain) drawable(frame *media.Sample) bool {
	first := frame.RTPHeaders[0].SequenceNumber
	if first != c.next {
		c.intact = false
	}
	c.next = frame.RTPHeaders[len(frame.RTPHeaders)-1].SequenceNumber + 1
	if !c.intact && !startsKeyFrame(frame.Data) {
		return false
	}
	c.intact = true
	return true
}

// startsKeyFrame says whether frame, H.264 in Annex B, is a key frame from its
// start: its SPS, then a picture that needs no frame before it.
func startsKeyFrame(frame []byte) bool {
	units := bytes.Split(frame, []byte{0, 0, 1})
	if len(units) < 2 || len(units[1]) == 0 || units[1][0]&0x1f != spsUnit {
		return false
	}
	for _, unit := range units[2:] {
		if len(unit) > 0 && unit[0]&0x1f == keyFrameUnit {
			return true
		}
	}
	return false
}

// The H.264 units startsKeyFrame looks for.
const (
	keyFrameUnit = 5
	spsUnit      = 7
)

// unwatched forgets the watch w of device, once, and tells the app, with why
// when it ended without device saying so.
func (s *Screen) unwatched(device string, w *watch, why error) {
	s.mu.Lock()
	was := s.watching[device] == w
	if was {
		delete(s.watching, device)
	}
	s.mu.Unlock()
	w.finish(why) // first, as closing ends it again without why
	w.pc.Close()
	if !was {
		return
	}
	ended := map[string]string{"device": device}
	if why != nil {
		ended["error"] = why.Error()
	}
	s.told("unwatched", ended)
}
