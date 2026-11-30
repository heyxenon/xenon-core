package device

import "regexp"

// listedChip finds a chip in llama-server's answer to --list-devices, an
// indented "NAME: description" line; with no chip it answers "(none)".
var listedChip = regexp.MustCompile(`(?m)^\s+[^\s(][^:]*: `)

// Chips are the tries, in order, each as the flags that choose its chip,
// given listed, llama-server's answer to --list-devices, or appRuns where the
// app runs llama-server and it can't be asked:
//
//  1. llama-server's own pick, with every layer on it, where it lists a chip
//     or can't be asked. llama.cpp takes a graphics card first, and on a phone
//     or a Mac the NPU or Metal, which say they are GPUs; a built-in graphics
//     chip only where there is none of those (llama.cpp src/llama.cpp:281), as
//     it shares the CPU's memory and can compute wrong: an AMD Radeon beside an
//     RTX on Windows wrote garbled answers. Without -ngl all, llama.cpp may
//     leave layers off a chip that doesn't report its memory. With no chip
//     listed it is left out: its pick would be the CPU, without the memory the
//     CPU try is told of (Fit), and an A33 took a window too big for it.
//  2. The CPU alone, with the picture file kept off every chip too. It is
//     last, as it always works.
//
// Starting each try, and moving on when one fails, is local.Start's job.
func Chips(listed []byte, appRuns bool) [][]string {
	cpu := []string{"--device", "none", "--no-mmproj-offload"}
	if appRuns || listedChip.Match(listed) {
		return [][]string{{"-ngl", "all"}, cpu}
	}
	return [][]string{cpu}
}
