package desktop

import (
	"math"
	"slices"

	"github.com/gen2brain/malgo"

	"github.com/heyxenon/xenon/libxenon/voice"
)

// The desktop apps have no sound code: their Go side opens the default mic
// itself, with miniaudio (WASAPI on Windows, PulseAudio or ALSA on Linux).

// Listen opens the default mic and hands hear its sound as it comes: 16 kHz
// mono float32 little-endian, 100 ms at a time. stop closes it.
func (Host) Listen(hear func(pcm []byte)) (stop func(), err error) {
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return nil, err
	}
	config := malgo.DefaultDeviceConfig(malgo.Capture)
	config.Capture.Format, config.Capture.Channels, config.SampleRate = malgo.FormatF32, 1, voice.Rate
	config.PeriodSizeInMilliseconds = 100
	device, err := malgo.InitDevice(ctx.Context, config, malgo.DeviceCallbacks{Data: func(_, in []byte, _ uint32) { hear(slices.Clone(in)) }})
	if err == nil {
		err = device.Start()
	}
	if err != nil {
		ctx.Uninit()
		ctx.Free()
		return nil, err
	}
	return func() {
		device.Uninit()
		ctx.Uninit()
		ctx.Free()
	}, nil
}

// Played says the person heard all xenon said: the desktop apps don't speak
// in the device's own voice, so talk never waits for it.
func (Host) Played() int64 { return math.MaxInt64 }
