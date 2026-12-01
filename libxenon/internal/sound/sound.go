// Package sound reads sound: recordings, and the float32 samples the apps
// hand Go.
package sound

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
)

// Read reads a recording as a mic at rate would hand it over: a mono 16-bit
// WAV file at rate, or raw float32 samples in a .f32 file.
func Read(path string, rate int) ([]float32, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if filepath.Ext(path) == ".f32" {
		return Floats(body), nil
	}
	if len(body) < 12 || string(body[:4]) != "RIFF" || string(body[8:12]) != "WAVE" {
		return nil, errors.New(path + " isn't a WAV file")
	}
	var format []byte
	for at := 12; at+8 <= len(body); {
		id, size := string(body[at:at+4]), int(binary.LittleEndian.Uint32(body[at+4:]))
		chunk := body[at+8 : min(at+8+size, len(body))]
		switch id {
		case "fmt ":
			format = chunk
		case "data":
			if len(format) < 16 || binary.LittleEndian.Uint16(format[2:]) != 1 || binary.LittleEndian.Uint32(format[4:]) != uint32(rate) || binary.LittleEndian.Uint16(format[14:]) != 16 {
				return nil, fmt.Errorf("%s isn't %d Hz mono 16-bit sound", path, rate)
			}
			pcm := make([]float32, len(chunk)/2)
			for i := range pcm {
				pcm[i] = float32(int16(binary.LittleEndian.Uint16(chunk[2*i:]))) / 32768
			}
			return pcm, nil
		}
		at += 8 + size + size%2
	}
	return nil, errors.New(path + " has no sound in it")
}

// Floats reads float32 little-endian samples.
func Floats(pcm []byte) []float32 {
	f := make([]float32, len(pcm)/4)
	for i := range f {
		f[i] = math.Float32frombits(binary.LittleEndian.Uint32(pcm[4*i:]))
	}
	return f
}

// Bytes writes samples as float32 little-endian.
func Bytes(pcm []float32) []byte {
	b := make([]byte, 4*len(pcm))
	for i, s := range pcm {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(s))
	}
	return b
}
