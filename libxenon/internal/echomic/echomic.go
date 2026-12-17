//go:build windows

// Package echomic hears the default mic through Windows' own echo
// cancelling, the Voice Capture DSP that calls use: it takes out of the mic
// whatever the default speaker plays, from any app.
package echomic

import (
	"encoding/binary"
	"errors"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/heyxenon/xenon-core/libxenon/internal/sound"
)

// rate is the sound handed over: 16 kHz, as hearing takes it.
const rate = 16000

// Open starts hearing and hands hear the mic's sound, echo taken out, as it
// comes: 16 kHz mono float32 little-endian, 100 ms at a time. stop stops
// it.
func Open(hear func(pcm []byte)) (stop func(), err error) {
	started, ended := make(chan error), make(chan struct{})
	var running atomic.Bool
	running.Store(true)
	go func() {
		defer close(ended)
		// COM wants the thread that made the DSP to use it.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil {
			started <- err
			return
		}
		defer windows.CoUninitialize()
		dsp, err := open()
		started <- err
		if err != nil {
			return
		}
		defer dsp.close()
		for running.Load() && dsp.drain(hear) {
			time.Sleep(10 * time.Millisecond)
		}
	}()
	if err := <-started; err != nil {
		<-ended
		return nil, err
	}
	return func() {
		running.Store(false)
		<-ended
	}, nil
}

// dsp is the Voice Capture DSP: its IMediaObject, and the buffer it writes
// its sound to.
type dsp struct {
	object *object
	out    *buffer
	heard  []byte // sound not handed over yet, less than a piece
}

// piece is how much sound is handed over at a time, in bytes of float32.
const piece = 4 * rate / 10

// object is a COM object: its table of methods first.
type object struct{ methods *[32]uintptr }

// open makes the DSP cancel the echo of one speaker in one mic, the
// defaults, and hand over 16-bit sound at rate.
// ponytail: the default devices; picking the mic and speaker the person chose needs IMMDeviceEnumerator.
func open() (*dsp, error) {
	var o *object
	if hr, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidVoiceCaptureDSP)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIMediaObject)), uintptr(unsafe.Pointer(&o))); failed(hr) {
		return nil, hresult("the Voice Capture DSP", hr)
	}
	d := &dsp{object: o, out: &buffer{methods: &bufferMethods}}
	if err := d.setup(); err != nil {
		d.close()
		return nil, err
	}
	return d, nil
}

func (d *dsp) setup() error {
	var properties *object
	if hr := call(d.object.methods[queryInterface], uintptr(unsafe.Pointer(d.object)), uintptr(unsafe.Pointer(&iidIPropertyStore)), uintptr(unsafe.Pointer(&properties))); failed(hr) {
		return hresult("the DSP's properties", hr)
	}
	defer call(properties.methods[release], uintptr(unsafe.Pointer(properties)))
	// One mic, echo cancelled; the DSP opens the devices itself.
	mode := propVariant{vt: vtI4, value: singleChannelAEC}
	if hr := call(properties.methods[setValue], uintptr(unsafe.Pointer(properties)), uintptr(unsafe.Pointer(&systemMode)), uintptr(unsafe.Pointer(&mode))); failed(hr) {
		return hresult("the DSP's mode", hr)
	}
	kind := dmoMediaType{majorType: mediaTypeAudio, subType: subTypePCM, fixedSizeSamples: 1, sampleSize: 2,
		formatType: formatWaveFormatEx, formatSize: waveFormatExSize, format: &pcm16}
	if hr := call(d.object.methods[setOutputType], uintptr(unsafe.Pointer(d.object)), 0, uintptr(unsafe.Pointer(&kind)), 0); failed(hr) {
		return hresult("the DSP's sound format", hr)
	}
	if hr := call(d.object.methods[allocateStreamingResources], uintptr(unsafe.Pointer(d.object))); failed(hr) {
		return hresult("the DSP's start", hr)
	}
	return nil
}

// drain takes all the sound the DSP has, hands hear each whole piece, and
// says whether the DSP still works.
func (d *dsp) drain(hear func(pcm []byte)) bool {
	for {
		out := outputDataBuffer{buffer: d.out}
		d.out.length = 0
		var status uint32
		if hr := call(d.object.methods[processOutput], uintptr(unsafe.Pointer(d.object)), 0, 1, uintptr(unsafe.Pointer(&out)), uintptr(unsafe.Pointer(&status))); failed(hr) {
			return false
		}
		d.heard = append(d.heard, floats(d.out.data[:d.out.length])...)
		if out.status&incomplete != 0 {
			continue
		}
		if len(d.heard) >= piece {
			hear(d.heard)
			d.heard = nil
		}
		return true
	}
}

func (d *dsp) close() {
	call(d.object.methods[freeStreamingResources], uintptr(unsafe.Pointer(d.object)))
	call(d.object.methods[release], uintptr(unsafe.Pointer(d.object)))
}

// floats turns 16-bit sound into float32 little-endian.
func floats(pcm []byte) []byte {
	out := make([]float32, len(pcm)/2)
	for i := range out {
		out[i] = float32(int16(binary.LittleEndian.Uint16(pcm[2*i:]))) / 32768
	}
	return sound.Bytes(out)
}

// buffer is an IMediaBuffer the DSP writes into: a second of sound. Go
// owns it, so it isn't counted.
type buffer struct {
	methods *[6]uintptr // first, as COM wants
	length  uint32
	data    [2 * rate]byte
}

var bufferMethods = [6]uintptr{
	windows.NewCallback(func(this *buffer, iid *windows.GUID, out **buffer) uintptr { // QueryInterface
		if *iid != iidIUnknown && *iid != iidIMediaBuffer {
			return eNoInterface
		}
		*out = this
		return 0
	}),
	windows.NewCallback(func(*buffer) uintptr { return 1 }), // AddRef
	windows.NewCallback(func(*buffer) uintptr { return 1 }), // Release
	windows.NewCallback(func(this *buffer, length uint32) uintptr { // SetLength
		if int(length) > len(this.data) {
			return eInvalidArg
		}
		this.length = length
		return 0
	}),
	windows.NewCallback(func(this *buffer, length *uint32) uintptr { // GetMaxLength
		*length = uint32(len(this.data))
		return 0
	}),
	windows.NewCallback(func(this *buffer, data **byte, length *uint32) uintptr { // GetBufferAndLength
		if data != nil {
			*data = &this.data[0]
		}
		if length != nil {
			*length = this.length
		}
		return 0
	}),
}

// call calls a COM method, its object first, and gives its HRESULT. A
// pointer made a uintptr in the call's arguments is moved to the heap and
// kept alive through it.
//
//go:uintptrescapes
func call(method uintptr, args ...uintptr) uintptr {
	hr, _, _ := syscall.SyscallN(method, args...)
	return hr
}

func failed(hr uintptr) bool { return int32(hr) < 0 }

func hresult(what string, hr uintptr) error {
	return errors.New(what + " failed: " + windows.Errno(hr).Error())
}

var coCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")

// Methods, by their place in the interfaces' tables.
const (
	queryInterface             = 0
	release                    = 2
	setOutputType              = 9  // IMediaObject
	allocateStreamingResources = 18 // IMediaObject
	freeStreamingResources     = 19 // IMediaObject
	processOutput              = 22 // IMediaObject
	setValue                   = 6  // IPropertyStore
)

const (
	clsctxInprocServer = 1
	vtI4               = 3
	singleChannelAEC   = 0
	incomplete         = 0x01000000 // DMO_OUTPUT_DATA_BUFFERF_INCOMPLETE
	eNoInterface       = 0x80004002
	eInvalidArg        = 0x80070057
)

var (
	clsidVoiceCaptureDSP = guid("745057c7-f353-4f2d-a7ee-58434477730e")
	iidIMediaObject      = guid("d8ad0f58-5494-4102-97c5-ec798e59bcf4")
	iidIMediaBuffer      = guid("59eff8b9-938c-4a26-82f2-95cb84cdc837")
	iidIPropertyStore    = guid("886d8eeb-8cf2-4446-8d02-cdba1dbdcf99")
	iidIUnknown          = guid("00000000-0000-0000-c000-000000000046")
	mediaTypeAudio       = guid("73647561-0000-0010-8000-00aa00389b71")
	subTypePCM           = guid("00000001-0000-0010-8000-00aa00389b71")
	formatWaveFormatEx   = guid("05589f81-c356-11ce-bf01-00aa0055595a")
	systemMode           = propertyKey{guid("6f52c567-0360-4bd2-9617-ccbf1421c939"), 2} // MFPKEY_WMAAECMA_SYSTEM_MODE
)

func guid(s string) windows.GUID {
	g, err := windows.GUIDFromString("{" + s + "}")
	if err != nil {
		panic(err)
	}
	return g
}

type propertyKey struct {
	id  windows.GUID
	pid uint32
}

// propVariant is a PROPVARIANT holding a VT_I4.
type propVariant struct {
	vt    uint16
	_     [3]uint16
	value int32
	_     [3]int32
}

// pcm16 is the sound the DSP hands over: mono 16-bit at rate.
var pcm16 = waveFormatEx{formatTag: 1, channels: 1, samplesPerSec: rate, avgBytesPerSec: 2 * rate, blockAlign: 2, bitsPerSample: 16}

// waveFormatExSize is WAVEFORMATEX's size in C, which packs it.
const waveFormatExSize = 18

type waveFormatEx struct {
	formatTag, channels           uint16
	samplesPerSec, avgBytesPerSec uint32
	blockAlign, bitsPerSample     uint16
	size                          uint16
}

type dmoMediaType struct {
	majorType, subType  windows.GUID
	fixedSizeSamples    int32
	temporalCompression int32
	sampleSize          uint32
	formatType          windows.GUID
	unknown             uintptr
	formatSize          uint32
	format              *waveFormatEx
}

type outputDataBuffer struct {
	buffer           *buffer
	status           uint32
	time, timeLength int64
}
