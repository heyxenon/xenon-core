package local

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

// programs are the names llama-server can have in Settings.Folder. On
// Android it is named like a library, as Android unpacks only files named
// like libraries into the folder an app may run programs from.
var programs = []string{"llama-server", "llama-server.exe", "libllama-server.so"}

// run starts llama-server with args: through Serve when it is set, so the
// app runs it, and otherwise as a child process with env added to its
// environment. The app's llama-server runs on the CPU's memory alone, so it
// is never given env.
func (s Settings) run(args, env []string) (<-chan string, func(), error) {
	if s.Serve != nil {
		ended, stop := s.Serve(args, port)
		return ended, stop, nil
	}
	program, err := program(s.Folder)
	if err != nil {
		return nil, nil, err
	}
	cmd := command(s.Folder, program, args...)
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return child(cmd)
}

// child starts cmd as a child process. It returns a channel that gets why
// the process ended, as exitWhy says, and a func that kills it.
func child(cmd *exec.Cmd) (<-chan string, func(), error) {
	started := make(chan error)
	ended := make(chan string, 1)
	go func() {
		// startChild on Linux needs the thread that started llama-server to
		// last until llama-server is done.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		err := startChild(cmd)
		started <- err
		if err == nil {
			_ = cmd.Wait()
			ended <- exitWhy(cmd.ProcessState)
		}
	}()
	if err := <-started; err != nil {
		return nil, nil, err
	}
	return ended, func() { _ = cmd.Process.Kill() }, nil
}

// build names the llama-server in Settings.Folder by its path, size and
// time, which every app update changes; "" where the app runs llama-server.
func (s Settings) build() string {
	program, err := program(s.Folder)
	if err != nil || s.Serve != nil {
		return ""
	}
	info, err := os.Stat(program)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s %d %d", program, info.Size(), info.ModTime().UnixNano())
}

// program is llama-server's path in folder.
func program(folder string) (string, error) {
	for _, name := range programs {
		path := filepath.Join(folder, name)
		if _, err := os.Stat(path); folder != "" && err == nil {
			return path, nil
		}
	}
	return "", &words.Word{Key: "model.no_llama"}
}

// command returns the command that runs program with its libraries found
// in folder. On Android it also finds the phone's own libraries, which the
// NPU's code loads from the system.
func command(folder, program string, args ...string) *exec.Cmd {
	path := folder
	if runtime.GOOS == "android" {
		path += ":/system/lib64:/vendor/lib64"
	}
	cmd := exec.Command(program, args...)
	cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+path, "ADSP_LIBRARY_PATH="+folder)
	return cmd
}

// exitWhy says why llama-server ended: "memory" when it was killed, most
// likely by the system freeing memory, "crashed" when it failed otherwise,
// "" when it exited cleanly.
func exitWhy(s *os.ProcessState) string {
	switch {
	case s.Success():
		return ""
	case s.Sys().(syscall.WaitStatus).Signal() == syscall.SIGKILL:
		return "memory"
	}
	return "crashed"
}

// listed is what the llama-server in folder answers to --list-devices, or
// nothing if it isn't there, fails or takes longer than timeout.
func listed(ctx context.Context, folder string, timeout time.Duration) []byte {
	program, err := program(folder)
	if err != nil {
		return nil
	}
	cmd := command(folder, program, "--list-devices")
	var out bytes.Buffer
	cmd.Stdout = &out
	ended, stop, err := child(cmd)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case why := <-ended:
		if why == "" {
			return out.Bytes()
		}
	case <-ctx.Done():
		// Killed without waiting for it to end, as a stuck driver may hold it a while longer.
		stop()
	}
	return nil
}
