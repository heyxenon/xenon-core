package screen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media/samplebuilder"
)

// Watch starts watching device's screen, replacing an earlier watch of it:
// each frame goes to the app until Unwatch, device stops sharing, or either
// drops off the network; then the app is told "unwatched", also when Watch
// itself fails.
func (s *Screen) Watch(ctx context.Context, device string) error {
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
	if err := s.offer(ctx, device, pc); err != nil {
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

// offer sends device the offer to watch its screen and takes its answer.
func (s *Screen) offer(ctx context.Context, device string, pc *webrtc.PeerConnection) error {
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		return err
	}
	<-gathered
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second) // a listed device that can't be reached
	defer cancel()
	body, _ := json.Marshal(pc.LocalDescription())
	req, _ := http.NewRequestWithContext(ctx, "POST", s.node.URL(device, "/screen"), bytes.NewReader(body))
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
	// Up to 4096 packets, about 5 MB, wait for a frame to complete, but not
	// past 200 ms of newer frames: a lost packet costs a key frame, not the
	// picture.
	frames := samplebuilder.New(4096, &codecs.H264Packet{}, track.Codec().ClockRate, samplebuilder.WithMaxTimeDelay(200*time.Millisecond))
	// A frame after a lost one says what changed since a picture this device
	// doesn't have, and the app would draw it as noise: until a key frame
	// comes, the picture holds and the sharer is asked again.
	broken := true
	for {
		packet, _, err := track.ReadRTP()
		if err != nil {
			return
		}
		frames.Push(packet)
		for frame := frames.Pop(); frame != nil; frame = frames.Pop() {
			if frame.PrevDroppedPackets > 0 {
				broken = true
			}
			if broken && !whole(frame.Data) {
				pc.WriteRTCP(lost)
				continue
			}
			broken = false
			s.shown(device, frame.Data)
		}
	}
}

// whole says whether frame, H.264 in Annex B, is a key frame: one that needs
// no frame before it.
func whole(frame []byte) bool {
	for i := 0; i+3 < len(frame); i++ {
		if frame[i] == 0 && frame[i+1] == 0 && frame[i+2] == 1 && frame[i+3]&0x1f == 5 {
			return true
		}
	}
	return false
}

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
