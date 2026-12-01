package screen

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"

	"github.com/Eyevinn/hi264/pkg/decoder"
	"github.com/Eyevinn/hi264/pkg/frame"
	"github.com/Eyevinn/hi264/pkg/yuv"
	"golang.org/x/image/draw"
)

// Picture's errors, short for a tool result.
var (
	errNotShown  = errors.New("not shown") // this device doesn't show the screen now
	errNoPicture = errors.New("no picture came")
)

// The picture a model gets, the same as every platform's screen tool gives.
const (
	pictureSide    = 1024 // the long side at most, in pixels
	pictureQuality = 70
)

// Picture is device's screen as it is now, from a key frame it is asked for:
// a JPEG, as the model's screen tools return. A key frame decodes on its own,
// so Go needs no full H.264 decoder and no app.
func (s *Screen) Picture(ctx context.Context, device string) ([]byte, error) {
	w := s.watchOf(device)
	if w == nil {
		return nil, errNotShown
	}
	ctx, cancel := context.WithTimeout(ctx, pictureWait)
	defer cancel()
	key, err := w.nextKeyFrame(ctx)
	if err != nil {
		return nil, err
	}
	decoded, err := decoder.New().DecodeAnnexB(key)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, shrunk(rgb(decoded)), &jpeg.Options{Quality: pictureQuality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Shows says whether device's screen shows here now.
func (s *Screen) Shows(device string) bool {
	w := s.watchOf(device)
	if w == nil {
		return false
	}
	select {
	case <-w.shown:
		return true
	default:
		return false
	}
}

// nextKeyFrame asks the watched device for a key frame and waits for it.
func (w *watch) nextKeyFrame(ctx context.Context) ([]byte, error) {
	select {
	case <-w.shown:
	case <-w.ended:
		return nil, errNotShown
	case <-ctx.Done():
		return nil, errNotShown // a watch that never showed waits for its person
	}
	w.mu.Lock()
	came := w.keyCame
	w.mu.Unlock()
	if err := w.askKey(); err != nil {
		return nil, err
	}
	select {
	case <-came:
	case <-w.ended:
		return nil, errNotShown
	case <-ctx.Done():
		return nil, errNoPicture
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.key, nil
}

// watchOf is this device's watch of device's screen, its own included, or
// nil when it watches none.
func (s *Screen) watchOf(device string) *watch {
	s.mu.Lock()
	defer s.mu.Unlock()
	if device == s.node.Name {
		return s.own
	}
	return s.watching[device]
}

// came takes frame, the newest of w's screen: the first shows it, and a key
// frame is kept for Picture.
func (w *watch) came(frame []byte) {
	if startsKeyFrame(frame) {
		w.keyFrame(frame)
	}
	w.showing.Do(func() { close(w.shown) })
}

// keyFrame keeps frame as w's newest key frame, for whoever waits for one.
func (w *watch) keyFrame(frame []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.key = frame
	close(w.keyCame)
	w.keyCame = make(chan struct{})
}

// rgb is f in colour, in the colours its encoder said it used.
func rgb(f *frame.Frame) image.Image {
	colours := yuv.ColorSpaceFromMatrixCoefficients(f.MatrixCoefficients)
	span := yuv.LimitedRange
	if f.VideoFullRangeFlag {
		span = yuv.FullRange
	}
	return yuv.FrameToImageCS(f, colours, span)
}

// shrunk is picture with its long side at most pictureSide.
func shrunk(picture image.Image) image.Image {
	size := picture.Bounds().Size()
	long := max(size.X, size.Y)
	if long <= pictureSide {
		return picture
	}
	out := image.NewRGBA(image.Rect(0, 0, size.X*pictureSide/long, size.Y*pictureSide/long))
	draw.ApproxBiLinear.Scale(out, out.Bounds(), picture, picture.Bounds(), draw.Src, nil)
	return out
}
