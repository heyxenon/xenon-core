//go:build !windows

package desktop

import "os/exec"

// speechProgram says text through speech-dispatcher, Linux's speech
// service.
const speechProgram = "spd-say"

// sayCommand says text, and ends once it is said.
func sayCommand(text string) *exec.Cmd {
	return exec.Command(speechProgram, "--wait", "--", text)
}

// stopSaying cancels what speech-dispatcher says, which goes on after
// spd-say ends. It cancels other apps' speech too, so it is only called
// while xenon speaks.
func stopSaying() {
	_ = exec.Command(speechProgram, "--cancel").Run()
}
