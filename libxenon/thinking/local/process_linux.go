package local

import (
	"os/exec"
	"syscall"
)

// startChild starts llama-server so the kernel kills it when xenon ends,
// however xenon ends; Go builds Android as Linux, so this covers Android
// too. The kernel sends that signal when the thread that started
// llama-server ends, so child holds that thread until llama-server has ended.
func startChild(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	return cmd.Start()
}
