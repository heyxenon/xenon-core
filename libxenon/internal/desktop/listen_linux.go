//go:build linux

package desktop

import (
	"errors"
	"os"
	"os/exec"
	"strings"
)

// The mic is opened through the sound server's echo-cancel filter where the
// person loaded one; the request must be set before miniaudio opens PulseAudio.
func init() {
	os.Setenv("PULSE_PROP", "media.role=phone filter.want=echo-cancel")
}

// listenEchoFree opens the mic as it is, and only claims echo cancelling when
// the sound server really has the filter loaded: asking for it does nothing otherwise.
func listenEchoFree(hear func(pcm []byte)) (stop func(), err error) {
	out, err := exec.Command("pactl", "list", "short", "modules").Output()
	if err != nil || !strings.Contains(string(out), "module-echo-cancel") {
		return nil, errors.New("this computer doesn't cancel the echo of xenon's voice")
	}
	return listen(hear)
}
