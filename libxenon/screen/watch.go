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
	"github.com/pion/webrtc/v4/pkg/media/samplebuilder"

	"github.com/heyxenon/xenon/libxenon/internal/words"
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
		switch state {
		case webrtc.PeerConnectionStateFailed: // nothing came from device for seconds
			s.unwatched(device, pc, &words.Word{Key: "watching.not_answering", Args: words.Args{"device": device}})
		case webrtc.PeerConnectionStateClosed:
			s.unwatched(device, pc, nil)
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
	if errors.Is(err, context.DeadlineExceeded) {
		return &words.Word{Key: "watching.not_answering", Args: words.Args{"device": device}}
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
// asks for a key frame at the start and after a loss, so the picture
// recovers.
func (s *Screen) receive(device string, pc *webrtc.PeerConnection, track *webrtc.TrackRemote) {
	lost := []rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: uint32(track.SSRC())}}
	pc.WriteRTCP(lost)
	frames := samplebuilder.New(packetsHeld, &codecs.H264Packet{}, track.Codec().ClockRate, samplebuilder.WithMaxTimeDelay(frameWait))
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

// unwatched forgets the watch of device on pc, once, and tells the app, with
// why when it ended without device saying so.
func (s *Screen) unwatched(device string, pc *webrtc.PeerConnection, why error) {
	s.mu.Lock()
	was := s.watching[device] == pc
	if was {
		delete(s.watching, device)
	}
	s.mu.Unlock()
	pc.Close()
	if !was {
		return
	}
	ended := map[string]string{"device": device}
	if why != nil {
		ended["error"] = why.Error()
	}
	s.told("unwatched", ended)
}
