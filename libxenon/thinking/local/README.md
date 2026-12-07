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

| File | Job | Names |
|---|---|---|
| `local.go` | start llama-server on one chip after another until one answers; start the natural voice on one of its own; the client that reaches it; restore and save the warmed prompt; close it; say why it ended | `Provider`, `Settings`, `Server`, `turn`, `Start`, `chipKept`, `keptOn`, `keep`, `launch`, `StartVoice`, `open`, `waitUntilAnswering`, `waitUntilLoaded`, `Client`, `call`, `healthy`, `window`, `restore`, `Save`, `slot`, `Close`, `Why`, `endedBy` |
| `flags.go` | llama-server's command line, the natural voice's too, from xenon.jsonc's `local` and the names it uses | `socketName`, `voiceSocket`, `port`, `savedPrompt`, `keptChip`, `flags`, `size`, `voiceFlags` |
| `config.go` | xenon.jsonc's `local` | `Config`, `seconds` |
| `process.go` | run llama-server as a child process or through the app; name its build; ask it for its chips | `programs`, `Settings.run`, `child`, `Settings.build`, `program`, `command`, `exitWhy`, `listed` |
| `process_linux.go`, `process_windows.go`, `process_other.go` | how the child starts on each system (see [device/README.md](device/README.md#per-os)) | `startChild`; on Windows `job` |
| `download.go` | Hugging Face: download a model once, search, list quantizations; `Get`, one file checked by its SHA-256, which voice downloads with too | `hub`, `quant`, `Files`, `file`, `Download`, `filesIn`, `fetch`, `Get`, `isPicture`, `counter`, `get`, `getJSON`, `repoFiles`, `SearchModels`, `Quants` |
| `device/` | memory, phone window, threads, chips | [device/README.md](device/README.md) |

## Types

```
local.Files  download.go:28           a model's files on this device
  Model    string   the model GGUF, or its part 1
  Picture  string   the mmproj GGUF it reads pictures with; "" if none

local.Settings  local.go:31           how llama-server runs
  Folder   string   the folder the app ships llama-server in (the app's "libs", bind's Xenon.libs)
  Dir      string   a short folder of the app's own for its socket: d.Dir, on iPhone os.TempDir()
  Think    bool     --reasoning on
  Config   Config   xenon.jsonc's local: the flags' values and the timeouts
  Serve    func(args, port) (ended <-chan string, stop func())
                    iPhone only: the app runs llama-server; ended gets exitWhy's words

local.Server  local.go:40             one running llama-server
  Window   int              tokens it holds: n_ctx from GET /props
  Ended    <-chan struct{}  closed once llama-server ended: closed, killed or crashed
  client   *http.Client     dials <Dir>/llama.sock; Client() returns it
  saved    string           <model folder>/prompt.slot
  why      string           "memory", "crashed" or "", set before Ended closes
  stop     func()           kills the child, or asks the app to stop
```


Private: `file` (`download.go:34`: `Name`, `Size`, `LFS.SHA256` of a repo file) and `turn`
(`local.go:53`: one llama-server at a time).

## Start

```
Start(ctx, files, settings)                                     local.go:59
  keptOn: <model folder>/chip.json, if the same llama-server (path,
    size, time: Settings.build) wrote it -> that chip is tried first   local.go:99
  only if it fails, or there is none: listed: llama-server --list-devices,
    at most listTimeoutSeconds                                  process.go:117
  device.Chips(listed, Serve != nil), without the kept one      local.go:64
  each try: launch                                              local.go:121
    take turn: the llama-server before has ended and given its memory back
    flags: device.Fit, device.Threads, --fit-ctx-max            flags.go:36
    open: remove a stale llama.sock; run (env from Fit added):
      program, command, child, startChild; or Serve             process.go:24
      a goroutine waits for the end: why set, turn back, Ended closed   local.go:187
    waitUntilAnswering: GET /health every healthPoll,
      at most startTimeoutSeconds; then GET /props -> Window    local.go:198
      failed: closed, and the next try
    loaded: keep writes chip.json with this chip                local.go:77
    restore: POST /slots/0?action=restore {"filename":"prompt.slot"},
      only if the file is there; refused -> deleted             local.go:275
    context.AfterFunc(ctx, Close)                               local.go:79

Save, once warmed: POST /slots/0?action=save {"filename":"prompt.slot.part"},
  renamed to prompt.slot once written in full                   local.go:287
Close: stop(), then wait for Ended                              local.go:304

StartVoice(ctx, files, voice, settings): the natural voice (Pocket TTS) on a llama-server
  of its own, outside turn, on <Dir>/voice.sock                  local.go:152
  voiceFlags: -m backbone --mmproj voices --tts-voice <voice> -np 1 --poll 0,
    and on Android --device none -t <device.Threads>             flags.go:75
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

A Tab S8 on its CPU, with `TestFit`'s first numbers (`device/memory_test.go:17`): 3233 of 7680 MiB
free, 679 MiB of files. The sum in llama-server is a sketch; the window is what the Tab reported
(`tab-pass.md`).

```
Go            device.Fit          --fit-target 7680 - (3233 - 256 - 679) = 5382     device/memory.go:45
              flags               --fit-ctx-max 32768 (a phone)                     flags.go:55
              run                 llama-server starts; launch returns at once       process.go:24
llama-server  --fit               room = 7680 - 5382 = 2298 MiB
              dry run at 32768    weights + window + work buffers, about 1.2 GB <= 2298: keep 32768
              load                /health answers 503 until loaded, then 200
Go            waitUntilAnswering  GET /health every 100 ms                          local.go:214
              window              GET /props -> n_ctx 32768 -> Server.Window         local.go:254
              thinking.Local      reply cap min(1024, 32768/4) = 1024; Use: tools and compaction
```

A dry run builds the model and its context with nothing allocated, so it reads no weights and
reserves no memory, and reads back what each chip would hold (llama.cpp `common/fit.cpp:58`).
Short of room, `--fit` also measures 4096 and takes the window on the straight line between the
two, rounded down to 256. It never tries another chip: `Start` does, with a new llama-server.

## Example: the S26 starts Qwen3.5 0.8B

Measured on the S26 (SM-S942U1, NPU) in `android-pass.md`, `slot-save.md`, `s26-npu-app.md` and
`memory-step.md`. `<M>` is the model's folder, `files/network/localmodels/unsloth/Qwen3.5-0.8B-GGUF/Q4_0`
in the app's data (`d.Dir` is `filesDir/network`, `android/shared/src/main/kotlin/dev/xenon/Join.kt:36`).

```
Files     Model    <M>/Qwen3.5-0.8B-Q4_0.gguf    484 MiB
          Picture  <M>/mmproj-F16.gguf           195 MiB
Settings  Folder   /data/app/~~...==/dev.xenon-...==/lib/arm64   (nativeLibraryDir, Settings.kt:14)
          Think    false
listed    "  HTP0: Hexagon (0 MiB, 0 MiB free)"
tries     1. -ngl all     2. --device none --no-mmproj-offload
```

Try 1, as `flags` builds it (`<Dir>` is `d.Dir`, `/data/user/0/dev.xenon/files/network`, so the
socket's path is 47 bytes). What follows was measured with `--device HTP0 -ngl all`; `-ngl all`
alone puts the same 50 layers on HTP0 (`phones-chip-sampling.md`):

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
`--device none --no-mmproj-offload --fit-target 5394 -t 3` and the rest the same (`tab-pass.md`).

On the NPU the log says `layer 3 is assigned to device HTP0`, and the process loads
`libggml-hexagon.so` and `/vendor/lib64/libcdsprpc.so` and opens `/dev/fastrpc-cdsp`. The weights
sit in DSP buffers: llama-server's RSS is 100 MB, against 1.28 GB on the CPU. `/props` says
`n_ctx` 32768, so `Window` is 32768 and `Gen.MaxOutputTokens` 1024. Writing runs at about
63 tok/s.

Seconds from the Start tap (`slot-save.md`):

```
                     first start             restored start (prompt.slot there)
listening            1.74                    1.54
restore done         -                       1.64
warm-up read         2,351 tokens in 0.65    33 tokens in 0.06
warmed               2.48                    1.72
saved                2.58                    1.80
first question       read 40 tokens, 0.26    read 87 tokens, 0.28
```

`prompt.slot` is 109,762,964 bytes (104.7 MiB).

## Flags

| Flag | Value | From | Why |
|---|---|---|---|
| `--host` | `<Settings.Dir>/llama.sock` | `socketName`, `flags.go:18` | a socket in the app's own folder: only this user, and on a phone only this app, reaches it, never the network or the tailnet, so it needs no key |
| `--port` | `8080` | `port`, `flags.go:24` | no port with a socket; the iPhone's in-app server is stopped by it |
| `-m` | `Files.Model` | | |
| `--jinja` | | `flags.go:47` | |
| `--reasoning` | `on` / `off` | `Settings.Think` | |
| `-np` | `1` | `local.slots` | one person talks to it |
| `--cache-ram` | `0` | `local.cacheRam` | no copies of other talks, as there is only the one |
| `--ctx-checkpoints` | `4` | `local.checkpoints` | llama.cpp keeps 32, about 19 MiB each on Qwen3.5, so about 600 MiB |
| `--slot-save-path` | the model's folder | `flags.go:49` | `prompt.slot` (`savedPrompt`, `flags.go:27`) is never another model's |
| `--device`, `-ngl`, `--no-mmproj-offload` | | `device.Chips` | |
| `--fit-target`, env `GGML_HEXAGON_MBUF` | | `device.Fit` | |
| `-t` | | `device.Threads`, Android | |
| `--fit-ctx-max` | `32768` | `local.phoneWindow`, Android and iPhone | the largest window `--fit` may pick: an agent chat with a few screenshots fits, more takes memory from the person's other apps; `--fit` still picks less when memory is short (`shared/llama/patches/fit-ctx-max.patch`) |
| `--mmproj` | `Files.Picture` | `flags.go:58` | only when there is a picture file |
| `--image-max-tokens` | `1024` | `local.pictureTokens` | Qwen-VL needs about 1024 to find things on a screen (llama.cpp issue 16842); a full-size screenshot doesn't fit a 5.5 GB phone |
| env `LD_LIBRARY_PATH`, `ADSP_LIBRARY_PATH` | `Folder`; Android adds `/system/lib64:/vendor/lib64` | `command`, `process.go:90` | llama-server's libraries are in `Folder`; on Android the NPU's code also loads the phone's own |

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
