package local

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"

	"github.com/heyxenon/xenon/libxenon/thinking/local/device"
)

const (
	// socketName is the socket llama-server listens on, in the app's own
	// folder Settings.Dir. Only this user, and on a phone only this app,
	// reaches it, never the network or the tailnet, so it needs no key.
	// llama-server takes a host ending in .sock as a socket.
	socketName = "llama.sock"
	// voiceSocket is the socket the natural voice's llama-server listens
	// on, beside socketName.
	voiceSocket = "voice.sock"
	// port is no port, as llama-server ignores it with a socket; the iPhone's
	// in-app llama-server is stopped by it (shared/llama/patches/ios/server.patch).
	port = 8080
	// savedPrompt is the file in the model's own folder llama-server keeps the
	// warmed-up prompt in between starts, so it is never another model's.
	savedPrompt = "prompt.slot"
	// keptChip is the file in the model's own folder that keeps the chip the
	// model last loaded on, so the next start tries it first.
	keptChip = "chip.json"
)

// flags are llama-server's whole command line for the model in f on chip,
// listening on socket, and what it needs added to its environment. A model
// the device can't hold at all is refused.
func flags(f Files, s Settings, chip []string, socket string) ([]string, []string, error) {
	c := s.Config
	fitted, env, err := device.Fit(c.Device, size(f.Model)+size(f.Picture), s.Serve != nil || slices.Contains(chip, "none"))
	if err != nil {
		return nil, nil, err
	}
	reasoning := "off"
	if s.Think {
		reasoning = "on"
	}
	args := append([]string{"--host", socket, "--port", strconv.Itoa(port),
		"-m", f.Model, "--jinja", "--reasoning", reasoning,
		"-np", strconv.Itoa(c.Slots), "--cache-ram", strconv.Itoa(c.CacheRAM), "--ctx-checkpoints", strconv.Itoa(c.Checkpoints),
		"--slot-save-path", filepath.Dir(f.Model)}, chip...)
	args = append(args, fitted...)
	if runtime.GOOS == "android" {
		args = append(args, "-t", strconv.Itoa(device.Threads(c.Device, os.DirFS("/"))))
	}
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		args = append(args, "--fit-ctx-max", strconv.Itoa(c.PhoneWindow))
	}
	if f.Picture != "" {
		args = append(args, "--mmproj", f.Picture, "--image-max-tokens", strconv.Itoa(c.PictureTokens))
	}
	return args, env, nil
}

func size(path string) int64 {
	if info, err := os.Stat(path); err == nil {
		return info.Size()
	}
	return 0
}

// voiceFlags are the natural voice's llama-server's whole command line for
// Pocket TTS in f speaking in voice, listening on socket. Its threads sleep
// between requests rather than poll, leaving the cores to the chat model.
// Android runs it on the CPU, as Pocket doesn't open on every phone's NPU or
// GPU, with as many threads as the chat model gets.
func voiceFlags(f Files, voice string, c Config, socket string) []string {
	args := []string{"--host", socket, "--port", strconv.Itoa(port),
		"-m", f.Model, "--mmproj", f.Picture, "--tts-voice", voice, "-np", strconv.Itoa(c.Slots), "--poll", "0"}
	if runtime.GOOS == "android" {
		args = append(args, "--device", "none", "-t", strconv.Itoa(device.Threads(c.Device, os.DirFS("/"))))
	}
	return args
}
