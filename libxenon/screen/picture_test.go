package screen

import (
	"bytes"
	"context"
	"image/jpeg"
	"testing"

	"github.com/Eyevinn/hi264/pkg/encode"
	"github.com/Eyevinn/hi264/pkg/yuv"

	"github.com/heyxenon/xenon/libxenon/network/networktest"
)

// A watcher's picture of a screen is the key frame the sharer sends when
// asked, as a JPEG; a screen it doesn't watch has none.
func TestPicture(t *testing.T) {
	control := networktest.Control(t)
	key := keyFrame(t, 64, 48)
	var sharer *Screen
	micros := int64(0)
	sharer, _ = start(t, control, "sharer", func(topic string, _ any) {
		if topic == "keyframe" {
			micros += 33_000
			sharer.Frame(key, micros)
		}
	}, nil)
	watcher, _ := start(t, control, "watcher", func(string, any) {}, func(string, []byte) {})
	if _, err := watcher.Picture(t.Context(), "sharer"); err != errNotShown {
		t.Fatalf("an unwatched screen gave %v", err)
	}
	if err := watcher.WatchShown(t.Context(), "sharer", 0); err != nil {
		t.Fatal(err)
	}
	picture, err := watcher.Picture(context.Background(), "sharer")
	if err != nil {
		t.Fatal(err)
	}
	got, err := jpeg.Decode(bytes.NewReader(picture))
	if err != nil {
		t.Fatal(err)
	}
	if size := got.Bounds().Size(); size.X != 64 || size.Y != 48 {
		t.Errorf("the picture is %v", size)
	}
}

// keyFrame is a grey screen of width × height as an encoder sends its key
// frame: SPS, PPS, then the picture.
func keyFrame(t *testing.T, width, height int) []byte {
	params := encode.EncodeParams{Width: width, Height: height}
	sps, err := encode.GenerateSPS(params)
	if err != nil {
		t.Fatal(err)
	}
	pps, err := encode.GeneratePPS(params)
	if err != nil {
		t.Fatal(err)
	}
	grid, colours := yuv.SolidGrid(width, height, yuv.RGBToYCbCr(128, 128, 128))
	idr, err := encode.GenerateIDR(params, grid, colours, 0)
	if err != nil {
		t.Fatal(err)
	}
	return append(append(sps, pps...), idr...)
}
