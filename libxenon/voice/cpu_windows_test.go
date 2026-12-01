package voice

import (
	"syscall"
	"time"
)

// cpuTime is the CPU this process has used.
func cpuTime() time.Duration {
	var c, e, k, u syscall.Filetime
	h, _ := syscall.GetCurrentProcess()
	syscall.GetProcessTimes(h, &c, &e, &k, &u)
	return time.Duration(k.Nanoseconds() + u.Nanoseconds())
}
