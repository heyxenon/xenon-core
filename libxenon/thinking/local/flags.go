package local

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"time"

	"github.com/heyxenon/xenon/libxenon/thinking/local/device"
)

const (
	// socketName is the socket llama-server listens on, in the app's own
	// folder Settings.Dir. Only this user, and on a phone only this app,
	// reaches it, never the network or the tailnet, so it needs no key.
	// llama-server takes a host ending in .sock as a socket.
	socketName = "llama.sock"
	// port is no port, as llama-server ignores it with a socket; the iPhone's
	// in-app llama-server is stopped by it (shared/llama/patches/ios/server.patch).
	port = 8080
	// slots is one, as one person talks to it.
	slots = 1
	// cacheRAM keeps no copies of other talks in memory, as there is only the one.
	cacheRAM = 0
	// checkpoints is how many saved points in a talk it keeps to go back to.
	// llama.cpp keeps 32 by default, about 19 MiB each on a hybrid model like
	// Qwen3.5, so about 600 MiB.
	checkpoints = 4
	// savedPrompt is the file in the model's own folder llama-server keeps the
	// warmed-up prompt in between starts, so it is never another model's.
	savedPrompt = "prompt.slot"
	// keptChip is the file in the model's own folder that keeps the chip the
	// model last loaded on, so the next start tries it first.
	keptChip = "chip.json"
	// phoneWindow is the largest window a phone gets: an agent chat with a few
	// screenshots fits, and more takes memory from the person's other apps.
	// --fit still picks a smaller one when memory is short, which -c would stop
	// (shared/llama/patches/fit-ctx-max.patch).
	phoneWindow = 32768
	// pictureTokens is the most tokens a picture may take: Qwen-VL needs about
	// 1024 to find things on a screen (llama.cpp issue 16842), and a full-size
	// screenshot doesn't fit a 5.5 GB phone.
	pictureTokens = 1024
	// healthPoll is how often Start asks llama-server whether the model has
	// loaded, short so the model answers soon after it loads.
	healthPoll = 100 * time.Millisecond
)

// The time limits, vars only so tests can shorten them.
var (
	// listTimeout is how long listing the chips may take: under a second on
	// every device measured, minutes with a stuck GPU driver.
	listTimeout = 10 * time.Second
	// startTimeout is how long one chip may take to load the model: 32 s at
	// most measured (an iPhone's first Metal setup), never with a stuck GPU driver.
	startTimeout = 3 * time.Minute
)

// flags are llama-server's whole command line for the model in f on chip,
// listening on socket, and what it needs added to its environment. A model
// the device can't hold at all is refused.
func flags(f Files, s Settings, chip []string, socket string) ([]string, []string, error) {
	fitted, env, err := device.Fit(size(f.Model)+size(f.Picture), s.Serve != nil || slices.Contains(chip, "none"))
	if err != nil {
		return nil, nil, err
	}
	reasoning := "off"
	if s.Think {
		reasoning = "on"
	}
	args := append([]string{"--host", socket, "--port", strconv.Itoa(port),
		"-m", f.Model, "--jinja", "--reasoning", reasoning,
		"-np", strconv.Itoa(slots), "--cache-ram", strconv.Itoa(cacheRAM), "--ctx-checkpoints", strconv.Itoa(checkpoints),
		"--slot-save-path", filepath.Dir(f.Model)}, chip...)
	args = append(args, fitted...)
	if runtime.GOOS == "android" {
		args = append(args, "-t", strconv.Itoa(device.Threads(os.DirFS("/"))))
	}
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		args = append(args, "--fit-ctx-max", strconv.Itoa(phoneWindow))
	}
	if f.Picture != "" {
		args = append(args, "--mmproj", f.Picture, "--image-max-tokens", strconv.Itoa(pictureTokens))
	}
	return args, env, nil
}

func size(path string) int64 {
	if info, err := os.Stat(path); err == nil {
		return info.Size()
	}
	return 0
}
