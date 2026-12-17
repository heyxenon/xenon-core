<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/media/mark.svg">
  <img src=".github/media/mark-light.svg" width="96" alt="xenon">
</picture>

# xenon-core

**The shared heart of [xenon](https://github.com/heyxenon/heyxenon): one Go library every app runs.**

[![checks](https://github.com/heyxenon/xenon-core/actions/workflows/checks.yml/badge.svg)](https://github.com/heyxenon/xenon-core/actions/workflows/checks.yml)
[![release](https://img.shields.io/github/v/release/heyxenon/xenon-core?color=3366e6&label=release)](https://github.com/heyxenon/xenon-core/releases)
[![licence: AGPL-3.0](https://img.shields.io/badge/licence-AGPL--3.0-3366e6)](LICENSE)

</div>

<br>

xenon is one assistant across your phone, watch, TV and computers. Each app is native, but the network, the chats, the tools and the model calls are the same Go code on every device. This is that code, plus what every app shares so they look and read the same.

## What's here

| Folder | What it is |
|---|---|
| [`libxenon/`](libxenon/README.md) | the Go library: the private network, chats, tools, plugins, voice and model calls, bound into each app with gomobile or as a C library |
| [`common/`](common/README.md) | words, icons, look, logo and font, and the generator that turns them into Kotlin, Swift and C# |
| [`llama/`](llama/README.md) | the `llama-server` build for models that run on your own device |
| [`hearing/`](hearing/build.sh) | the speech-to-text libraries voice uses on the device |
| [`libxenon/cmd/`](libxenon/cmd/README.md) | the small servers: `xenon-join` (join by code) and `xenon-relay` |

## How the apps use it

Each app repository has this one as a submodule at `core/`, pinned to a tested commit. Its build runs:

```sh
core/libxenon/build.sh android   # or apple, or desktop
```

which builds the library into the app (an `.aar`, an `.xcframework`, a DLL or `xenon-stdio`), and runs `common/generate`, which writes the look, icons and words into the app beside it.

## Build and test

Needs Go 1.27.3 or newer. `gomobile` for Android and Apple (`go install golang.org/x/mobile/cmd/gomobile@latest`, then `gomobile init`), and Docker for the `llama-server` builds.

```sh
(cd libxenon && go test ./...)
(cd common/generate && go test ./...)
```

The servers are plain Go programs: `go build ./cmd/xenon-join` in `libxenon`.

## The xenon repositories

| Repository | What it is |
|---|---|
| [heyxenon](https://github.com/heyxenon/heyxenon) | start here: what xenon is, install, and links |
| [xenon-core](https://github.com/heyxenon/xenon-core) | the Go library every app runs, plus words, icons, look and local-model builds |
| [xenon-android](https://github.com/heyxenon/xenon-android) | Android phone, TV and Wear OS, in Kotlin and Compose |
| [xenon-apple](https://github.com/heyxenon/xenon-apple) | Mac, iPhone and Apple Watch, in Swift and SwiftUI |
| [xenon-desktop](https://github.com/heyxenon/xenon-desktop) | Windows and Linux, in C# and Avalonia |

## Releases

A release of xenon-core is a tag (`v1.2.3`) with notes; the apps move their submodule to it. `tools/release.sh <version>` makes one.

## Contributing

Pull requests are welcome. Start with [CONTRIBUTING.md](CONTRIBUTING.md). To report a vulnerability, see [SECURITY.md](SECURITY.md). Everyone here follows the [code of conduct](CODE_OF_CONDUCT.md).

## Licence

Free software under the [GNU Affero General Public License v3.0](LICENSE). The software it builds on, and their licences, are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
