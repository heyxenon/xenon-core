# device

Fits llama-server to this device: its memory, its CPU cores and its chips.
It imports only the standard library and `internal/words` (and cgo in `memory_ios.go`). `thinking/local` calls
`Chips` (`local.go`), `Fit` and `Threads` (`flags.go`); `voice` calls `Total` (`download.go`) to pick smaller speech models when memory is low. How those flags are used: [../README.md](../README.md).

## The four functions

| Function | In -> out | Called by, when | Acts on |
|---|---|---|---|
| `Chips(listed []byte, appRuns bool) [][]string` `chips.go` | llama-server's `--list-devices` text, and whether the app runs it -> the tries in order, each as its flags: llama-server's own pick, then the CPU, where a chip is listed or the app runs it (iPhone); else the CPU alone | `local.Start`, once per start, only if the chip kept in `chip.json` fails or there is none | every OS, the same |
| `Fit(c Config, files int64, cpu bool) (flags, env []string, err error)` `memory.go` | bytes of model + picture file, whether this try is the CPU -> `--fit-target <MiB>` or nothing, or `errNoRoom`; for a chip, `GGML_HEXAGON_MBUF` for llama-server's environment | `flags`, every try | where memory is known: Android, Linux, iPhone, Windows |
| `Threads(c Config, sys fs.FS) int` `threads.go` | the file system at `/` -> the `-t` count, 1 to 3 | `flags`, every try | Android |
| `Total() int64` `memory.go` | -> all the device's memory in bytes, or 0 where the OS doesn't say | `voice`'s `Config.LowEnd`, when it picks what to download | where memory is known |

`flags` passes `cpu` as `s.Serve != nil || slices.Contains(chip, "none")` (`flags.go`), so
every iPhone try counts as the CPU.

## Settings

xenon.jsonc's `device`, under `thinking.local`, read into `Config` (`config.go`):

| Setting | Value | Why |
|---|---|---|
| `marginMB` | 256 | left free on the CPU for reading a picture, which `--fit` doesn't count; Qwen3.5 0.8B's picture reader takes 78 MiB for a 1024-token screenshot |
| `npuRoomMB` | 1024 | kept out of what the NPU is told it has: what llama.cpp holds on the CPU side, which `--fit` doesn't count, and room for the person's other apps |
| `backgroundCores` | 3 | the fewest cores Android gives an app behind Home on the phones measured (an A33, a Pixel 10); more threads than cores wait on each other |

## Variables

| Name | Value | Why | File |
|---|---|---|---|
| `memory` (var) | `meminfo`; on iOS and Windows set in `init` | returns `(free, total)` bytes, 0 where the system doesn't say; tests replace it | `memory.go`, `memory_ios.go`, `memory_windows.go` |
| `errNoRoom` | the word `model.no_room`: "This device doesn't have enough memory for this model. Pick a smaller one." | the only refusal | `memory.go` |
| `listedChip` (var) | a regexp for an indented `NAME: description` line | finds a chip in `--list-devices`; with none it says `(none)` | `chips.go` |

Private helpers: `meminfo` (`memory.go`), `memoryStatus` and `globalMemoryStatusEx`
(`memory_windows.go`), `allowedCPUs` (`threads.go`), `cpuList` (`threads.go`).

## Examples

**Chips** (`chips_test.go`):

```
"  HTP0: Hexagon (0 MiB, 0 MiB free)"    (a chip listed)
  -> 1. -ngl all                            llama-server's own pick, every layer on it
     2. --device none --no-mmproj-offload   the CPU, always last
"  (none)", or nothing (listing failed or took over listTimeoutSeconds)
  -> 1. --device none --no-mmproj-offload
appRuns (iPhone)
  -> 1. -ngl all   2. --device none --no-mmproj-offload
```

llama.cpp's pick (`src/llama.cpp`): a graphics card first, and on a phone or a Mac the NPU
or Metal, which report as GPUs; a built-in GPU only if there is none of those:

```
PC    Vulkan0: AMD Radeon (built in)  Vulkan1: RTX 3070 (a card)   -> the RTX 3070   (not measured yet)
S26   HTP0: Hexagon (the NPU)                                      -> HTP0, all 50 layers (measured)
Mac   Metal                                                        -> MTL0, all 25 layers (measured)
```

With no chip listed its pick is the CPU, but without the CPU try's `--fit-target`, as Go counts it
a chip, so `--fit` takes all memory as free. On the A33 (no NPU) it kept 32768 and grew to
1.30 GB before the test's memory guard killed it; the CPU try cut the window to 28416. So then
only the CPU is tried.

They are not sorted by free memory: a built-in GPU's free memory is shared RAM, so on a desktop with a built-in AMD Radeon and an RTX 3070 the Radeon
came first, and it wrote garbled answers. The chip that loaded last goes before both tries:
[../README.md](../README.md#start).

**Fit.** `files` is Qwen3.5 0.8B Q4_0 (484 MiB) + `mmproj-F16` (195 MiB) = 679 MiB
(`memory_test.go`). The rule:

```
chip try: env GGML_HEXAGON_MBUF=,,<max(free - 1 GiB, 0)>M      if free is known; --fit counts the weights
CPU try:  files + marginMB > total          -> errNoRoom
          else --fit-target total - (free - marginMB - files)   (MiB)
```

```
free   total  try     -> flags                 env GGML_HEXAGON_MBUF
3233   7680   CPU     -> --fit-target 5382     -
1717   5632   CPU     -> --fit-target 4850     -
 500   5632   CPU     -> --fit-target 6067     -        over total: --fit takes its smallest window
1982   2957   CPU     -> --fit-target 1910     -        (an iPhone SE's numbers)
 700    800   CPU     -> errNoRoom                       679 + 256 > 800
3233   7680   chip    -> nothing               ,,2209M
   0      0   any     -> nothing               -        (Mac)
4486      ?   HTP0    -> nothing               ,,3462M  (S26)
```

`--fit` counts all of the CPU's memory as free and an NPU's as none. `--fit-target` is the
margin it leaves, so on the CPU it plans with `free - marginMB - files`; `GGML_HEXAGON_MBUF`,
which `local` adds to llama-server's environment only, tells the NPU how much there is.

**Threads** (`threads_test.go`). `Cpus_allowed_list: 0-7` from `proc/self/status`, then each
CPU's `sys/devices/system/cpu/cpuN/cpu_capacity`. A fast core has at least half the top
capacity; the answer is the fast cores, at most `backgroundCores`:

```
S26       741 741 741 741 741 741 1024 1024  -> 8 fast -> 3
Tab       261 261 261 261 805 805 805 1024   -> 4 fast -> 3
A33       252 252 252 252 252 252 1024 1024  -> 2 fast -> 2
Pixel 10  207 207 824 824 824 824 824 1024   -> 6 fast -> 3
no cpu_capacity files                        -> 3
```

## Per OS

| | Android | iPhone | Mac | Linux | Windows |
|---|---|---|---|---|---|
| `Chips` | `-ngl all`, then the CPU, if a chip is listed (S26); else the CPU alone (A33) | `-ngl all`, then the CPU | as on Android | as on Android | as on Android |
| `Fit` memory from | `/proc/meminfo` | `os_proc_available_memory`, and pages x page size | none: no `/proc/meminfo`, so no flag; llama-server's `--fit` alone | `/proc/meminfo` | `GlobalMemoryStatusEx` |
| `Fit` `--fit-target` | CPU try | every try | never | CPU try | CPU try |
| `Threads` | yes | no | no | no | no |

Only these files differ by system:

- `memory_ios.go` (here): only iOS says what memory an app may still use, so it replaces
  `memory`. On iOS free memory is what the app may use before iOS closes it.
- `memory_windows.go` (here): Windows has no `/proc/meminfo`, so it replaces `memory` with what
  `GlobalMemoryStatusEx` says is available now and in all.
- `../process_linux.go`: Linux, and Android with it, ties llama-server to xenon
  (`Pdeathsig`), so the kernel ends it if xenon crashes.
- `../process_windows.go`: Windows puts llama-server in a job object, a group of processes that
  Windows ends when xenon ends, however it ends (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`).
- `../process_other.go` (macOS): starts llama-server as if by llama.cpp's own router
  (`LLAMA_SERVER_ROUTER_PORT`), so it exits when its stdin closes, which happens when xenon ends,
  however it ends. On iOS the app runs llama-server itself (`Settings.Serve`).

`Threads` is chosen by `runtime.GOOS` in `../flags.go`; the phone window cap, `--fit-ctx-max`, is a
flag in `../flags.go`.
