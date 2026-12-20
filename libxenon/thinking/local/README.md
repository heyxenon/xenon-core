# local

Runs a model on this device with llama.cpp's own `llama-server`, which the app ships. It
downloads the model, starts and stops llama-server, and hands `thinking` the HTTP client that reaches it
through a socket. It imports nothing from ADK or genai: `thinking.Local` makes the agent's model.
What it tells the person it fails with as a word from `common/words` (`model.no_room`,
`model.never_answered`, `model.crashed`, ...), which bind hands the app as it is.

Where it sits, and the order of everything from `bind.New` to `bind.Stop`: [../README.md](../README.md).

The socket, a file in the app's own folder: no TCP port, no key.

```
 thinking.Local: openaimodel  ---+                    Server.Client(): an http.Client whose
 local: /health /props /slots ---+-- http://llama/... Transport dials "unix" <Dir>/llama.sock;
                                 |                    the host "llama" is never looked up
                                 v
                  <Settings.Dir>/llama.sock           Dir: d.Dir, on iPhone os.TempDir(), as a
                                 ^                    socket's path holds at most 103 bytes there;
                                 |                    a stale one is removed
                  llama-server --host <Dir>/llama.sock --port 8080   (8080: the iPhone's stop only)
```

## Files

| File | Job |
|---|---|
| `local.go` | start llama-server on one chip after another until one answers; start the natural voice on one of its own; the client that reaches it; restore and save the warmed prompt; close it; say why it ended |
| `flags.go` | llama-server's command line, the natural voice's too, from xenon.jsonc's `local` and the names it uses |
| `config.go` | xenon.jsonc's `local` |
| `process.go` | run llama-server as a child process or through the app; name its build; ask it for its chips |
| `process_linux.go`, `process_windows.go`, `process_other.go` | how the child starts on each system (see [device/README.md](device/README.md#per-os)) |
| `download.go` | Hugging Face: download a model once, search, list quantizations; `Get`, one file checked by its SHA-256, which voice downloads with too. Chat models come from the repo's main branch, so each file is checked against the SHA-256 Hugging Face lists now; voice models are pinned to a commit |
| `device/` | memory, threads, chips ([device/README.md](device/README.md)) |

## Types

```
local.Files  download.go           a model's files on this device
  Model    string   the model GGUF, or its part 1
  Picture  string   the mmproj GGUF it reads pictures with; "" if none

local.Settings  local.go           how llama-server runs
  Folder   string   the folder the app ships llama-server in (the app's "libs", bind's Xenon.libs)
  Dir      string   a short folder of the app's own for its socket: d.Dir, on iPhone os.TempDir()
  Think    bool     --reasoning on
  Config   Config   xenon.jsonc's local: the flags' values and the timeouts
  Serve    func(args, port) (ended <-chan string, stop func())
                    iPhone only: the app runs llama-server; ended gets exitWhy's words

local.Server  local.go             one running llama-server
  Window   int              tokens it holds: n_ctx from GET /props
  Ended    <-chan struct{}  closed once llama-server ended: closed, killed or crashed
  client   *http.Client     dials <Dir>/llama.sock; Client() returns it
  saved    string           <model folder>/prompt.slot
  why      string           "memory", "crashed" or "", set before Ended closes
  stop     func()           kills the child, or asks the app to stop
```


Private: `file` (`download.go`: `Name`, `Size`, `LFS.SHA256` of a repo file) and `turn`
(`local.go`: one llama-server at a time).

## Start

```
Start(ctx, files, settings)                                     local.go
  keptOn: <model folder>/chip.json, if the same llama-server (path,
    size, time: Settings.build) wrote it -> that chip is tried first   local.go
  only if it fails, or there is none: listed: llama-server --list-devices,
    at most listTimeoutSeconds                                  process.go
  device.Chips(listed, Serve != nil), without the kept one      local.go
  each try: launch                                              local.go
    take turn: the llama-server before has ended and given its memory back
    flags: device.Fit, device.Threads, --fit-ctx-max            flags.go
    open: remove a stale llama.sock; run (env from Fit added):
      program, command, child, startChild; or Serve             process.go
      a goroutine waits for the end: why set, turn back, Ended closed   local.go
    waitUntilAnswering: GET /health every healthPoll,
      at most startTimeoutSeconds; then GET /props -> Window    local.go
      failed: closed, and the next try
    loaded: keep writes chip.json with this chip                local.go
    restore: POST /slots/0?action=restore {"filename":"prompt.slot"},
      only if the file is there; refused -> deleted             local.go
    context.AfterFunc(ctx, Close)                               local.go

Save, once warmed: POST /slots/0?action=save {"filename":"prompt.slot.part"},
  renamed to prompt.slot once written in full                   local.go
Close: stop(), then wait for Ended                              local.go

StartVoice(ctx, files, voice, settings): the natural voice (Pocket TTS) on a llama-server
  of its own, outside turn, on <Dir>/voice.sock                  local.go
  voiceFlags: -m backbone --mmproj voices --tts-voice <voice> -np 1 --poll 0,
    and on Android --device none -t <device.Threads>             flags.go
  open, waitUntilLoaded (at most startTimeoutSeconds), then context.AfterFunc(ctx, Close)
```

## How the window is chosen

Two steps share it, and neither can do it alone:

| | Go, before llama-server starts: `flags` | llama-server, as it starts: `--fit`, on by default |
|---|---|---|
| Knows | the device's free memory, now | how much memory each window takes for this model |
| Can't | measure the model | see the free memory: it takes all of the CPU's to be free, and an NPU's to be none |
| Does | tells it the room it has, `--fit-target` on the CPU or `GGML_HEXAGON_MBUF` on an NPU (`device.Fit`), and caps a phone at 32768 (`--fit-ctx-max`) | measures the model at its largest window, and at 4096 if that doesn't fit, without loading it; takes the largest that fits; then loads |

Go learns what it took from `GET /props` (`window`): the tools the model gets, when the chat is
compacted, and the reply cap all depend on it.

A Tab S8 on its CPU, with `TestFit`'s first numbers (`device/memory_test.go`): 3233 of 7680 MiB
free, 679 MiB of files. The sum in llama-server is a sketch; the window is what the Tab reported.

```
Go            device.Fit          --fit-target 7680 - (3233 - 256 - 679) = 5382     device/memory.go
              flags               --fit-ctx-max 32768 (a phone)                     flags.go
              run                 llama-server starts; launch returns at once       process.go
llama-server  --fit               room = 7680 - 5382 = 2298 MiB
              dry run at 32768    weights + window + work buffers, about 1.2 GB <= 2298: keep 32768
              load                /health answers 503 until loaded, then 200
Go            waitUntilAnswering  GET /health every 100 ms                          local.go
              window              GET /props -> n_ctx 32768 -> Server.Window         local.go
              thinking.Local      reply cap min(1024, 32768/4) = 1024; Use: tools and compaction
```

A dry run builds the model and its context with nothing allocated, so it reads no weights and
reserves no memory, and reads back what each chip would hold (llama.cpp's `common/fit.cpp`).
Short of room, `--fit` also measures 4096 and takes the window on the straight line between the
two, rounded down to 256. It never tries another chip: `Start` does, with a new llama-server.

## Example: the S26 starts Qwen3.5 0.8B

A Galaxy S26, which has an NPU. `<M>` is the model's folder,
`files/network/localmodels/unsloth/Qwen3.5-0.8B-GGUF/Q4_0` in the app's data (`d.Dir` is
`filesDir/network`, set in xenon-android's `android/shared/src/main/kotlin/dev/xenon/Join.kt`).

```
Files     Model    <M>/Qwen3.5-0.8B-Q4_0.gguf    484 MiB
          Picture  <M>/mmproj-F16.gguf           195 MiB
Settings  Folder   /data/app/~~...==/dev.xenon-...==/lib/arm64   (nativeLibraryDir, xenon-android's Settings.kt)
          Think    false
listed    "  HTP0: Hexagon (0 MiB, 0 MiB free)"
tries     1. -ngl all     2. --device none --no-mmproj-offload
```

Try 1, as `flags` builds it (`<Dir>` is `d.Dir`, `/data/user/0/dev.xenon/files/network`, so the
socket's path is 47 bytes). `-ngl all` puts every layer on the NPU, HTP0:

```
<Folder>/libllama-server.so
  --host <Dir>/llama.sock --port 8080
  -m <M>/Qwen3.5-0.8B-Q4_0.gguf --jinja --reasoning off
  -np 1 --cache-ram 0 --ctx-checkpoints 4 --slot-save-path <M>
  -ngl all
  -t 3
  --fit-ctx-max 32768
  --mmproj <M>/mmproj-F16.gguf --image-max-tokens 1024

env  LD_LIBRARY_PATH=<Folder>:/system/lib64:/vendor/lib64   ADSP_LIBRARY_PATH=<Folder>
     GGML_HEXAGON_MBUF=,,3462M      4486 MiB free (a raw run) - 1 GiB
```

No `--fit-target`: it is an NPU try. Where the NPU fails, as on the Tab S8, try 2 runs with
`--device none --no-mmproj-offload --fit-target 5394 -t 3` and the rest the same.

On the NPU the log says `layer 3 is assigned to device HTP0`, and the process loads
`libggml-hexagon.so` and `/vendor/lib64/libcdsprpc.so` and opens `/dev/fastrpc-cdsp`. The weights
sit in DSP buffers, not in llama-server's own memory. `/props` says `n_ctx` 32768, so `Window` is
32768 and `Gen.MaxOutputTokens` 1024. The next start restores `prompt.slot`, so the warm-up reads only
what changed instead of the whole prompt again.

## Flags

| Flag | Value | From | Why |
|---|---|---|---|
| `--host` | `<Settings.Dir>/llama.sock` | `socketName`, `flags.go` | a socket in the app's own folder: only this user, and on a phone only this app, reaches it, never the network or the tailnet, so it needs no key |
| `--port` | `8080` | `port`, `flags.go` | no port with a socket; the iPhone's in-app server is stopped by it |
| `-m` | `Files.Model` | | |
| `--jinja` | | `flags.go` | |
| `--reasoning` | `on` / `off` | `Settings.Think` | |
| `-np` | `1` | `local.slots` | one person talks to it |
| `--cache-ram` | `0` | `local.cacheRam` | no copies of other talks, as there is only the one |
| `--ctx-checkpoints` | `4` | `local.checkpoints` | llama.cpp keeps 32, about 19 MiB each on Qwen3.5, so about 600 MiB |
| `--slot-save-path` | the model's folder | `flags.go` | `prompt.slot` (`savedPrompt`, `flags.go`) is never another model's |
| `--device`, `-ngl`, `--no-mmproj-offload` | | `device.Chips` | |
| `--fit-target`, env `GGML_HEXAGON_MBUF` | | `device.Fit` | |
| `-t` | | `device.Threads`, Android | |
| `--fit-ctx-max` | `32768` | `local.phoneWindow`, Android and iPhone | the largest window `--fit` may pick: an agent chat with a few screenshots fits, more takes memory from the person's other apps; `--fit` still picks less when memory is short (`llama/patches/fit-ctx-max.patch`) |
| `--mmproj` | `Files.Picture` | `flags.go` | only when there is a picture file |
| `--image-max-tokens` | `1024` | `local.pictureTokens` | Qwen-VL needs about 1024 to find things on a screen (llama.cpp issue 16842); a full-size screenshot doesn't fit a 5.5 GB phone |
| env `LD_LIBRARY_PATH`, `ADSP_LIBRARY_PATH` | `Folder`; Android adds `/system/lib64:/vendor/lib64` | `command`, `process.go` | llama-server's libraries are in `Folder`; on Android the NPU's code also loads the phone's own |

`local.*` is in xenon.jsonc, under `thinking`. Not flags, from there too:
- **`healthPollSeconds`** 0.1 between `/health` asks while the model loads, so it answers soon after.
- **`listTimeoutSeconds`** 10 for listing the chips: under a second on every device measured, minutes
  with a stuck GPU driver.
- **`startTimeoutSeconds`** 180 per try: 32 s at most measured (an iPhone's first Metal setup).
  Tests shorten both timeouts through `Settings.Config`.

## Tests

- `local_test.go` `TestQuant`: the quantization in GGUF file names, e.g. `UD-Q4_K_XL`, `MXFP4`.
- `local_test.go` `TestListHangs`: the stand-in llama-server hangs listing chips; Start uses the CPU after `listTimeoutSeconds`.
- `local_test.go` `TestNoChip`: no chip listed, as on the A33; the CPU at once.
- `local_test.go` `TestGPUNeverAnswers`: the test binary as llama-server (`asLlamaServer`) lists a chip, then never answers on its own pick, as with a stuck GPU driver; Start moves on to the CPU after `startTimeoutSeconds` (2 s in the tests).
- `local_test.go` `TestChipKept`: the first start goes GPU (hangs), then the CPU; the next goes to the kept CPU at once, without asking for the chips; after an app update (a new llama-server) the GPU is tried again.
- `device/`: `TestChips`, `TestFit`, `TestThreads`, with the values in [device/README.md](device/README.md#examples).
- `bind/local_test.go` `TestLocalModelLifecycle`: stopped at launch, start, GPU to CPU fallback, answers a message off the network on the socket past a stale `llama.sock`, kill reads as memory (on Windows as a crash), restore, a refused `prompt.slot`, stop, and the word `send` gets while stopped, starting and killed.
- `bind/local_test.go` `TestLocalModelGone`: a turn llama-server drops halfway ends with `chat.model_gone`.
- `bind/local_test.go` `TestChoosingModels`: the same model with another device to think on keeps llama-server running, another local model takes its place, a cloud model closes it.
