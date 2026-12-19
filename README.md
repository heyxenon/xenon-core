<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/media/header-dark.svg">
  <img src=".github/media/header-light.svg" width="720" alt="xenon-core: the shared Go library every xenon app is built on">
</picture>

# xenon-core

**The Go library every [xenon](https://github.com/heyxenon/heyxenon) app runs.**

[![checks](https://github.com/heyxenon/xenon-core/actions/workflows/checks.yml/badge.svg)](https://github.com/heyxenon/xenon-core/actions/workflows/checks.yml)
[![licence: AGPL-3.0](https://img.shields.io/badge/licence-AGPL--3.0-3366e6)](LICENSE)
[![openssf scorecard](https://img.shields.io/ossf-scorecard/github.com/heyxenon/xenon-core)](https://scorecard.dev/viewer/?uri=github.com/heyxenon/xenon-core)
[![openssf best practices](https://www.bestpractices.dev/projects/18388/badge)](https://www.bestpractices.dev/projects/18388)

</div>

Each xenon app is native, but the network, the chats, the tools, the plugins, voice and the model calls are this same Go code on every device. This repository also holds what every app shares so they look and read the same: words, icons, colours, logo and font.

## What it runs on

The library is built into the Android app (Android phone, Fire TV, Wear OS) and the Mac and iPhone apps with gomobile, into Windows as a C library, and into Linux as a `xenon-stdio` process. The Apple Watch carries its own network core, in [xenon-apple](https://github.com/heyxenon/xenon-apple).

## The code

| Folder | What it is |
|---|---|
| [`libxenon/`](libxenon/README.md) | the Go library: network, chats, tools, plugins, voice, screens and model calls |
| [`libxenon/cmd/`](libxenon/cmd/README.md) | `xenon-stdio` and `xenon-c` for desktop, and the servers `xenon-join` (join by code) and `xenon-relay` (the watch's connections) |
| [`libxenon/xenon.jsonc`](libxenon/xenon.jsonc) | the settings the apps ship with: server addresses, models, limits |
| [`common/`](common/README.md) | words, icons, look, logo and font, and the generator that writes them into Kotlin, Swift and C# |
| [`llama/`](llama/README.md) | the `llama-server` build for models that run on the device |
| [`hearing/`](hearing/build.sh) | the speech-to-text libraries voice uses on the device |

How the parts fit is in [architecture](https://github.com/heyxenon/heyxenon/blob/main/docs/architecture.md).

## How the apps use it

Each app repository has this one as a submodule at `core/`, pinned to a tested commit. Its build runs:

```sh
core/libxenon/build.sh android   # or apple, or desktop
```

which builds the library into the app (an `.aar`, an `.xcframework`, a DLL or `xenon-stdio`), and runs `common/generate`, which writes the look, icons, words and licence notices into the app beside it.

## Build and test

Needs Go 1.27.3 or newer. `gomobile` for Android and Apple (`go install golang.org/x/mobile/cmd/gomobile@latest`, then `gomobile init`), and Docker for the `llama-server` builds.

```sh
(cd libxenon && go test ./...)
(cd common/generate && go test ./...)
```

The servers are plain Go programs: `go build ./cmd/xenon-join` in `libxenon`. To run your own network, run Headscale and these servers, and change the addresses in `xenon.jsonc` before you build the apps.

## Releases

A release of xenon-core is a tag (`v1.2.3`) with notes; the apps move their submodule to it. `tools/release.sh <version>` makes one.

## Contributing

Pull requests are welcome: see [CONTRIBUTING.md](CONTRIBUTING.md). A change an app needs lands here first. Report vulnerabilities privately, as in [SECURITY.md](https://github.com/heyxenon/.github/blob/main/SECURITY.md).

## Licence

Copyright (C) 2026 Gokul Adethya and Indresh P.

[AGPL-3.0](LICENSE). Third-party licences are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

Additional permission under GNU AGPL version 3 section 7: the copyright holders also allow you to distribute this program, or a work based on it, through an app store whose terms add restrictions the AGPL would otherwise forbid (for example, limits on devices or copy protection), as long as you still offer the Corresponding Source under the AGPL. This permission covers only the code we own; third-party code keeps its own licence.
