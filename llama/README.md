# llama

Builds llama.cpp's own `llama-server`, which every xenon app ships for local
models, with a few patches of ours on top. One script, one pinned release,
one folder per device kind.

## Where things are

```
build.sh        build.sh <flavour> -> prints the folder that holds llama-server
                LLAMA, LLAMA_COMMIT    the pinned release and the commit it must be
                IMAGE, UBUNTU, MINGW   the build images, pinned by digest
smoke.sh        smoke.sh <folder> <model.gguf> [mmproj.gguf]: the drafts test
                (tests/draft_smoke.py, taken out of the patch), run twice:
                -np 1 --cache-ram 0 (xenon's flags), then -np 2 --cache-ram 256
patches/        applied to every flavour, in name order
  alloc-failed-reserve.patch
  cpu-f16-prec.patch
  fit-ctx-max.patch
  hexagon-view-read.patch
  metal-needs-simdgroup.patch
  speculative-draft.patch
patches/ios/    applied to the ios flavour only, after the ones above
  server.patch
```

Callers: `shared/libxenon/build.sh` (macos-arm64, ios, windows-x64,
linux-x64, linux-arm64) and `android/stage-llama.sh` (android).

## The patches

```
alloc-failed-reserve   a reserve that failed to allocate is allocated again, instead of running on missing buffers
  where     every device; mtmd ignores the reserve's result, so the picture reader hits it under memory pressure
  measured  read in ggml-alloc.c and mtmd; the same SIGSEGV is upstream issue #23422
  upstream  yes: 7 lines in the one function every caller goes through (#23422 closed stale, #28014 unmerged)

cpu-f16-prec           F16 weights multiply F16 inputs again, only where the graph's precision hints allow it
  where     phones that read pictures on the CPU
  measured  A33, picture-reader shapes: 69.1 -> 13.4 ms per matmul (5x); text graph untouched
  upstream  yes: the CPU half of #31854's plan, which nobody is writing

fit-ctx-max            --fit-ctx-max N: the largest context --fit may set, which still shrinks when memory is short
  where     every device; phones cap at 32768, in place of overriding the model's trained length
  measured  Qwen3.5 0.8B on the Mac: the same n_ctx as --override-kv context_length=32768 at every
            --fit-target tried (32768, 17664, 4096), and the same router memory measurement
  upstream  maybe: no issue or PR found

hexagon-view-read      a view of a tiled weight is read through its source, so it comes out unpacked
  where     Snapdragon NPU (HTP0)
  measured  round 1: picture embedding cosine 0.657 against the CPU; stock b12675 on the S26 now gives 0.99983
            without it, so it may go: run TestVisionOnNPU in the app on stock first
  upstream  on #31104 (open) if it is still needed

metal-needs-simdgroup  a GPU without simdgroup reduction (Apple6 and older) is not listed, so the CPU runs it all
  where     iPhone SE (A13)
  measured  without it: 531 graph splits and 0.31 tok/s; the CPU alone does 6.8-17 tok/s. Not yet run on the SE
  upstream  maybe: no issue or PR found

speculative-draft      a voice client's draft answers the real request; the newest request stops the draft
  where     phones that run the model on the CPU
  measured  first reply token after the turn, 0.8B: Tab S8 (CPU) 50 ms from a draft, against 140-209 ms
            without; S26 (NPU) 20 ms against 71-100 ms. The Mac gains only a few ms
  upstream  no: request fields of xenon's own (tools/server/README-draft.md in the patch)

ios/server             llama-server as a function on a thread of the app, stopped by its port
  where     iPhone and iPad, which run no child processes
  upstream  no: an app embedding
```

The notes behind each number: memory-fit, f16-prec, device-choice and
s26-results, metal-patch, spec-ab-tab and spec-fix in xenon-todo/research.

## Flavours

```
flavour       built on            how                                     output
------------  ------------------  --------------------------------------  ------------------------------------------
android       linux (docker)      Snapdragon toolchain image: every CPU   llama-server, libllama*.so, libggml*.so,
                                  variant + Hexagon NPU, OpenCL off       libggml-cpu-android_*, libggml-htp-v*.so
macos-arm64   a Mac               Metal, library embedded                 llama-server + *.dylib
linux-x64     linux (docker)      CPU variants + Vulkan                   llama-server + *.so
linux-arm64   linux (docker)      CPU variants                            llama-server + *.so
windows-x64   linux (docker)      llvm-mingw, CPU variants + Vulkan       llama-server.exe + *.dll
ios           a Mac               static libs folded into one dynamic     llama.xcframework (iphoneos + simulator)
                                  framework per SDK, patches/ios on top
```

Every output also has llama.cpp's LICENSE.

## Caching

```
$XENON_LLAMA_CACHE (default ~/.cache/xenon-llama)
  <LLAMA>-<key>/<flavour>/

key = first 12 hex of sha256( build.sh + patches/*.patch + patches/<flavour>/*.patch )
```

A folder with a LICENSE is a finished build: build.sh prints it and stops.
Any change to build.sh, a common patch or that flavour's own patches makes a
new key, so the next call builds again. Nothing deletes old folders.

## Bumping the pin

1. Set `LLAMA` (the release tag) and `LLAMA_COMMIT` (its commit) in build.sh.
2. Build a flavour this machine can make: `./build.sh macos-arm64`. A patch
   that no longer applies stops the build there: fix it, or drop it if
   upstream fixed the bug.
3. `./smoke.sh <folder it printed> <model.gguf> [mmproj.gguf]` must end in
   ALL PASS twice.
4. Build the other flavours the apps ship (`android`, `ios`, ...).
