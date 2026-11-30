//go:build !linux && !windows

package local

import (
	"os/exec"
	"slices"
)

// startChild starts llama-server. macOS can't have the kernel end a child with
// its parent, so llama-server is started as if by llama.cpp's own router
// (LLAMA_SERVER_ROUTER_PORT): once the model is loaded, it reads its stdin and
// exits when that ends. Only xenon holds the other end, which Wait closes after
// llama-server ends, and the system closes when xenon ends, however it ends.
// --list-devices is started as it is, as a router's child prints the list to
// stderr instead.
func startChild(cmd *exec.Cmd) error {
	if !slices.Contains(cmd.Args, "--list-devices") {
		if _, err := cmd.StdinPipe(); err != nil {
			return err
		}
		cmd.Env = append(cmd.Env, "LLAMA_SERVER_ROUTER_PORT=0")
	}
	return cmd.Start()
}
