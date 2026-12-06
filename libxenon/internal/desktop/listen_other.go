//go:build !windows && !linux

package desktop

import "errors"

// listenEchoFree has no echo cancelling to hear through: PipeWire and
// PulseAudio cancel echo only in a module the person loads, which changes
// their sound devices for every app.
func listenEchoFree(func(pcm []byte)) (stop func(), err error) {
	return nil, errors.New("this computer doesn't cancel the echo of xenon's voice")
}
