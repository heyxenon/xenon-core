package desktop

import (
	"os/exec"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// speechProgram says text through Windows' speech synthesizer
// (System.Speech).
const speechProgram = "powershell"

// say reads the text from stdin as UTF-8, so any language comes through
// whole.
const say = "[Console]::InputEncoding = [Text.Encoding]::UTF8; Add-Type -AssemblyName System.Speech; " +
	"(New-Object System.Speech.Synthesis.SpeechSynthesizer).Speak([Console]::In.ReadToEnd())"

// sayCommand says text, and ends once it is said. It opens no window, as
// the app is a window of its own.
func sayCommand(text string) *exec.Cmd {
	cmd := exec.Command(speechProgram, "-NoProfile", "-NonInteractive", "-Command", say)
	cmd.Stdin = strings.NewReader(text)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	return cmd
}

// stopSaying has nothing to stop: the speech ends with its PowerShell.
func stopSaying() {}
