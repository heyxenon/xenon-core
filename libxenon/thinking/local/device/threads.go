// Package device fits llama-server to this device: its memory, the window a
// phone holds, its CPU cores and its chips.
package device

import (
	"io/fs"
	"slices"
	"strconv"
	"strings"
)

// backgroundCores is the fewest cores Android gives an app behind Home on the phones measured.
const backgroundCores = 3

// Threads is how many threads llama-server uses on Android: the fast cores
// the app may run on, at most backgroundCores, or backgroundCores where the
// system doesn't say. Behind Home, Android moves the app onto a few slow
// cores, and more threads than cores wait on each other until the answer all
// but stops; in front, slow cores hold the fast ones back. Behind Home the
// phones measured gave it 3 cores (an A33, a Pixel 10) or 4; the app isn't
// allowed to read Android's own lists of them.
func Threads(sys fs.FS) int {
	allowed, err := allowedCPUs(sys)
	if err != nil {
		return backgroundCores
	}
	capacity := make([]int, len(allowed))
	for i, cpu := range allowed {
		text, err := fs.ReadFile(sys, "sys/devices/system/cpu/cpu"+strconv.Itoa(cpu)+"/cpu_capacity")
		if err != nil {
			return backgroundCores
		}
		if capacity[i], err = strconv.Atoi(strings.TrimSpace(string(text))); err != nil {
			return backgroundCores
		}
	}
	highest, fast := slices.Max(capacity), 0
	for _, c := range capacity {
		if 2*c >= highest {
			fast++
		}
	}
	return min(fast, backgroundCores)
}

// allowedCPUs are the CPUs this process may run on.
func allowedCPUs(sys fs.FS) ([]int, error) {
	status, err := fs.ReadFile(sys, "proc/self/status")
	if err != nil {
		return nil, err
	}
	_, list, _ := strings.Cut(string(status), "Cpus_allowed_list:")
	list, _, _ = strings.Cut(list, "\n")
	return cpuList(list)
}

// cpuList are the CPUs in a list as Linux writes it, e.g. "0-1,4-5".
func cpuList(list string) ([]int, error) {
	var cpus []int
	for _, part := range strings.Split(strings.TrimSpace(list), ",") {
		from, to, isRange := strings.Cut(part, "-")
		if !isRange {
			to = from
		}
		first, err := strconv.Atoi(from)
		if err != nil {
			return nil, err
		}
		last, err := strconv.Atoi(to)
		if err != nil {
			return nil, err
		}
		for cpu := first; cpu <= last; cpu++ {
			cpus = append(cpus, cpu)
		}
	}
	return cpus, nil
}
