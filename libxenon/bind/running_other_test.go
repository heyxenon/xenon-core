//go:build !windows

package bind

import (
	"os"
	"syscall"
)

// running says whether the process pid is still alive.
func running(pid int) bool {
	p, err := os.FindProcess(pid)
	return err == nil && p.Signal(syscall.Signal(0)) == nil
}
