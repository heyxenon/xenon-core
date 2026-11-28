package screen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/pion/rtcp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/pion/webrtc/v4/pkg/media/samplebuilder"
)

// Watch starts watching device's screen, replacing an earlier watch of it:
// each frame goes to the app until Unwatch, device stops sharing, or either
// drops off the network; then the app is told "unwatched", also when Watch
// itself fails. size is the long side of the largest picture this device
// shows, in pixels, or 0 to leave it to device.
func (s *Screen) Watch(ctx context.Context, device string, size int) error {
	pc, err := s.api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return err
	}
	recvonly := webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, recvonly); err != nil {
		pc.Close()
		return err
	}
	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) { s.receive(device, pc, track) })
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			s.unwatched(device, pc)
		}
	})
	s.mu.Lock()
	old := s.watching[device]
	s.watching[device] = pc
	s.mu.Unlock()
	if old != nil {
		old.Close()
	}
	if err := s.offer(ctx, device, size, pc); err != nil {
		pc.Close()
		return err
	}
	return nil
}

// Unwatch stops watching device's screen.
func (s *Screen) Unwatch(device string) {
	s.mu.Lock()
	pc := s.watching[device]
	s.mu.Unlock()
	if pc != nil {
		pc.Close()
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
// asks for a key frame at the start and after a loss, so the picture
// recovers.
func (s *Screen) receive(device string, pc *webrtc.PeerConnection, track *webrtc.TrackRemote) {
	lost := []rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: uint32(track.SSRC())}}
	pc.WriteRTCP(lost)
	frames := samplebuilder.New(packetsHeld, &codecs.H264Packet{}, track.Codec().ClockRate,
		samplebuilder.WithMaxTimeDelay(frameWait), samplebuilder.WithRTPHeaders(true))
	var chain chain
	for {
		packet, _, err := track.ReadRTP()
		if err != nil {
			return
		}
		frames.Push(packet)
		for frame := frames.Pop(); frame != nil; frame = frames.Pop() {
			if !chain.drawable(frame) {
				pc.WriteRTCP(lost)
				continue
			}
			s.shown(device, frame.Data)
		}
	}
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

// unwatched forgets the watch of device on pc, once, and tells the app.
func (s *Screen) unwatched(device string, pc *webrtc.PeerConnection) {
	s.mu.Lock()
	was := s.watching[device] == pc
	if was {
		delete(s.watching, device)
	}
	s.mu.Unlock()
	pc.Close()
	if was {
		s.told("unwatched", map[string]string{"device": device})
	}
}
