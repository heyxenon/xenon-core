package device

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/heyxenon/xenon/libxenon/internal/words"
)

// margin is memory left free for reading a picture, which --fit doesn't count on the CPU alone.
const margin = 256 << 20

// npuRoom is memory an NPU try keeps out of what it tells --fit: what
// llama.cpp holds on the CPU side, which --fit doesn't count, and room for the
// person's other apps. --fit already counts the weights and the picture
// reader, so the files' size isn't taken off as well; the S26 keeps 1.3-1.6 GB
// free with a 4B loaded (s26-npu-window.md).
const npuRoom = 1 << 30

var errNoRoom = &words.Word{Key: "model.no_room"}

// memory is how much memory this device has free now, and all it has; 0
// where the system doesn't say.
var memory = meminfo

// Fit has llama-server size the window to the memory this device has free
// now, through its flags and the environment it adds to llama-server's.
// --fit reads a graphics card's free memory itself, but it takes all of the
// CPU's memory to be free and an NPU's to be none, so Fit tells the NPU how
// much there is, less npuRoom, and tells --fit how much of the CPU's memory to
// leave. On the CPU --fit also leaves out the picture file and the copy of the
// model it rearranges for speed, so the files' size stands in for those. There Fit
// also leaves margin free for reading a picture: Qwen3.5 0.8B's picture
// reader takes 78 MiB for a 1024-token screenshot. margin stays small, as iOS
// keeps back what the system needs and Android closes background apps to
// make room. Short of room, --fit gives its smallest window and the system
// makes room, so only a model the device can't hold at all is refused.
func Fit(files int64, cpu bool) (flags, env []string, err error) {
	free, total := memory()
	if free == 0 {
		return nil, nil, nil
	}
	// A llama-server that just ended gives its memory back over a moment (0.3 s
	// on the S26), so wait, at most a second, until free memory stops rising.
	for range 10 {
		time.Sleep(100 * time.Millisecond)
		next, _ := memory()
		if next <= free+64<<20 {
			break
		}
		free = next
	}
	if !cpu {
		// The NPU (Qualcomm's Hexagon) reports as its memory the third size here.
		return nil, []string{"GGML_HEXAGON_MBUF=,," + strconv.FormatInt(max(free-npuRoom, 0)>>20, 10) + "M"}, nil
	}
	if files+margin > total {
		return nil, nil, errNoRoom
	}
	return []string{"--fit-target", strconv.FormatInt((total-(free-margin-files))>>20, 10)}, nil, nil
}

// meminfo reads Linux's MemAvailable and MemTotal, which Android has too.
func meminfo() (free, total int64) {
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer file.Close()
	for lines := bufio.NewScanner(file); lines.Scan(); {
		name, kB, _ := strings.Cut(lines.Text(), ":")
		n, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(kB), " kB"), 10, 64)
		switch name {
		case "MemAvailable":
			free = n << 10
		case "MemTotal":
			total = n << 10
		}
	}
	return free, total
}
