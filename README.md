<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/media/header-dark.svg">
  <img src=".github/media/header-light.svg" width="720" alt="xenon-core: the shared Go library inside the xenon apps">
</picture>

# xenon-core

**The shared Go library inside the [xenon](https://github.com/heyxenon/heyxenon) apps.**

[![checks](https://github.com/heyxenon/xenon-core/actions/workflows/checks.yml/badge.svg)](https://github.com/heyxenon/xenon-core/actions/workflows/checks.yml)
[![licence: AGPL-3.0](https://img.shields.io/badge/licence-AGPL--3.0-3366e6)](LICENSE)
[![openssf scorecard](https://img.shields.io/ossf-scorecard/github.com/heyxenon/xenon-core)](https://scorecard.dev/viewer/?uri=github.com/heyxenon/xenon-core)
[![openssf best practices](https://www.bestpractices.dev/projects/18388/badge)](https://www.bestpractices.dev/projects/18388)

</div>

Every xenon app is written for its own OS: Kotlin on Android, Swift on Apple, C# on Windows and Linux. xenon-core is the part they all share. It's written once, in Go, so the network, chats, tools and plugins behave the same in every app. New to xenon? Start with the [overview](https://github.com/heyxenon/heyxenon).

**Not in this repo:** each app's screens and the OS code only it can run, such as Accessibility, the Bluetooth radio, the doorbell and screen capture, which live in xenon-android, xenon-apple and xenon-desktop; the Apple Watch's own core, in xenon-apple; and how xenon's server is hosted ([where the code is](https://github.com/heyxenon/heyxenon/blob/main/docs/architecture.md#where-the-code-is)).

## What it does

- **Your network.** It joins the device to your network, keeps one link open to each of your other devices, and tells them what this device can do.
- **Chats.** It keeps a copy of every chat on the device, and works out which device answers each chat.
- **The model.** It sends what you asked to the model, runs the tools the model picks, and hands back the reply. The model can be an AI provider with an API key, a ChatGPT plan, your own server, a model on this device, or the model running on another of your devices.
- **Tools.** It offers this device's tools to your other devices, and lets the model use theirs. A **tool** is one action on a device, such as open an app or tap.
- **Voice.** It turns your voice into text on the device, and carries your voice to another device when you talk through it.
- **Screens and control.** It carries a screen to the device that wants to see it, and taps and keys back the other way. It also picks which device taps and types on another, including through a Bluetooth keyboard.
- **Plugins.** It runs the small automations xenon writes for you, within their limits.
- **Updates.** On Android, Windows and Linux, it checks a signed list of versions and hands the new version to the app.
- **What every app shares:** the app's text, icons and look, in [`common/`](common/README.md).

## Where it runs

| App | How xenon-core is inside |
|---|---|
| Android phone, TV, Wear OS ([xenon-android](https://github.com/heyxenon/xenon-android)) | an Android library, built with gomobile |
| iPhone, iPad, Mac ([xenon-apple](https://github.com/heyxenon/xenon-apple)) | an Apple framework, built with gomobile |
| Windows ([xenon-desktop](https://github.com/heyxenon/xenon-desktop)) | a C library, loaded by the app |
| Linux ([xenon-desktop](https://github.com/heyxenon/xenon-desktop)) | `xenon-stdio`, a small program the app runs beside itself. Loaded as a library, Go changes how the process's signal handlers run, and that crashes .NET's garbage collector ([why](libxenon/cmd/xenon-stdio/main.go)) |

The Apple Watch can't run xenon-core. It has its own smaller core, written in Rust, in xenon-apple. That core reads this repository's settings file and reaches your network through xenon's server.

The store builds (Google Play and App Store) are coming. They will build this code with the Go build tag `store`. With it, and with the app leaving out its own screen tools, a store build will never read or tap the screen of the device it runs on ([what changes](https://github.com/heyxenon/heyxenon/blob/main/docs/platforms.md#store-builds-coming)).

## How it works

The app handles what only the OS allows, and xenon-core does the rest.

```mermaid
flowchart LR
  app["The app: its screens, taps, Bluetooth, screen capture"] -->|"Call(name, args)"| core["xenon-core: network, chats, model, tools, voice"]
  core -->|"Host"| app
  core <-->|"your network"| others["Your other devices"]
  core -->|"what you asked"| ai["Your model"]
```

The app calls xenon-core through one function, `Call(name, args)`, with JSON in and out. When xenon-core needs the OS, it calls the app back through the `Host` interface: to update what the app shows, use Bluetooth, tap and press keys, show frames of another device's screen, open a web page, speak, or read and write secrets. Both live in [`libxenon/bind`](libxenon/bind).

How the parts fit together across devices, with diagrams, is in [architecture](https://github.com/heyxenon/heyxenon/blob/main/docs/architecture.md).

## The code

| Folder | What it is |
|---|---|
| [`libxenon/`](libxenon/README.md) | xenon-core itself: one folder per part, most with their own README |
| [`libxenon/tools/catalogue/`](libxenon/tools/catalogue) | every tool, once, with the kinds of device it runs on |
| [`libxenon/cmd/`](libxenon/cmd/README.md) | the Windows library, the Linux program, and the parts of xenon's server for join codes, adding and removing devices, and the Apple Watch |
| [`libxenon/xenon.jsonc`](libxenon/xenon.jsonc) | the settings the apps ship with: server addresses, models, limits |
| [`common/`](common/README.md) | the app's text, icons and look, and the generator that writes them into each app |
| [`llama/`](llama/README.md) | the build of the model server for a model on the device |
| [`hearing/`](hearing/build.sh) | the build of sherpa-onnx and ONNX Runtime, the speech libraries that turn your voice into text on the device |
| [`tools/`](tools/release.sh) | the release script, which uploads a release's files and has GitHub sign them |

<details>
<summary>Every tool, by device</summary>

This comes straight from the catalogue. The Apple Watch offers no tools.

✓ offered · B needs another device of yours: the iPhone's Bluetooth keyboard · — not offered

**Set.** Models that can only read a little at a time get fewer tools, so there's room left for the conversation. A small model gets the essential set, a medium one also the standard set, and a large one also the extended set ([sizes](https://github.com/heyxenon/heyxenon/blob/main/docs/architecture.md#numbers-worth-knowing)).

| Tool | What it does | Set | Android | TV | Wear OS | iPhone | Mac | Windows | Linux |
|---|---|---|:-:|:-:|:-:|:-:|:-:|:-:|:-:|
| `device_state` | battery, lock, app in front | essential | ✓ | — | ✓ | ✓ | ✓ | ✓ | ✓ |
| `devices` | list your devices | essential | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `list_apps` | list apps that can open | essential | ✓ | ✓ | — | — | ✓ | ✓ | ✓ |
| `open_app` | open an app | essential | ✓ | ✓ | ✓ | — | ✓ | ✓ | ✓ |
| `screen` | read the screen | essential | ✓ | ✓ | — | — | ✓ | ✓ | ✓ |
| `swipe` | swipe across the screen | essential | ✓ | — | — | — | — | — | — |
| `tap` | tap a button or field | essential | ✓ | — | — | — | ✓ | ✓ | ✓ |
| `type` | type into a field | essential | ✓ | ✓ | — | — | ✓ | ✓ | ✓ |
| `use_device` | list or run another device's tools | essential | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `add_reminder` | add a reminder | standard | ✓ | — | — | ✓ | — | — | — |
| `delete_skill` | delete a skill | standard | ✓ | ✓ | — | ✓ | ✓ | ✓ | ✓ |
| `list_files` | list files | standard | ✓ | ✓ | — | ✓ | ✓ | ✓ | ✓ |
| `list_plugins` | list plugins | standard | ✓ | ✓ | — | ✓ | ✓ | ✓ | ✓ |
| `list_reminders` | list reminders | standard | ✓ | — | — | ✓ | — | — | — |
| `list_skills` | list skills | standard | ✓ | ✓ | — | ✓ | ✓ | ✓ | ✓ |
| `list_triggers` | list what can start plugins | standard | ✓ | ✓ | — | ✓ | ✓ | ✓ | ✓ |
| `notify` | post xenon's own notification | standard | ✓ | — | — | ✓ | ✓ | ✓ | ✓ |
| `press_key` | press a key or shortcut | standard | ✓ | — | — | — | ✓ | ✓ | ✓ |
| `read_skill` | read a skill | standard | ✓ | ✓ | — | ✓ | ✓ | ✓ | ✓ |
| `remove_plugin` | remove a plugin, after you say yes | standard | ✓ | ✓ | — | ✓ | ✓ | ✓ | ✓ |
| `scroll` | scroll a window | standard | — | — | — | — | ✓ | ✓ | ✓ |
| `send_files` | send files to another device | standard | ✓ | ✓ | — | ✓ | ✓ | ✓ | ✓ |
| `set_alarm` | set an alarm | standard | ✓ | — | ✓ | — | — | — | — |
| `set_timer` | set a timer | standard | ✓ | — | ✓ | — | — | — | — |
| `share_screen` | show this screen to another device | standard | ✓ | ✓ | — | ✓ | ✓ | ✓ | ✓ |
| `signal` | send a signal to plugins | standard | ✓ | ✓ | — | ✓ | ✓ | ✓ | ✓ |
| `write_plugin` | write a plugin | standard | ✓ | ✓ | — | ✓ | ✓ | ✓ | ✓ |
| `write_skill` | write a skill | standard | ✓ | ✓ | — | ✓ | ✓ | ✓ | ✓ |
| `act_on_notice` | reply to or dismiss a notification | extended | ✓ | — | — | — | — | — | — |
| `add_event` | add a calendar event | extended | ✓ | — | — | ✓ | — | — | — |
| `bluetooth_key` | press a key, as a Bluetooth keyboard | extended | ✓ | — | — | B¹ | ✓ | ✓ | ✓ |
| `bluetooth_status` | list Bluetooth keyboards and their devices | extended | ✓ | — | — | B¹ | ✓ | ✓ | ✓ |
| `bluetooth_swipe` | swipe, as a Bluetooth keyboard | extended | ✓ | — | — | B¹ | ✓ | ✓ | ✓ |
| `bluetooth_tap` | tap, as a Bluetooth keyboard | extended | ✓ | — | — | B¹ | ✓ | ✓ | ✓ |
| `bluetooth_type` | type, as a Bluetooth keyboard | extended | ✓ | — | — | B¹ | ✓ | ✓ | ✓ |
| `do` | several steps in one go | extended | ✓ | — | — | — | ✓ | ✓ | ✓ |
| `do_not_disturb` | turn Do Not Disturb on or off | extended | ✓ | — | — | — | — | — | ✓ |
| `drag` | drag from one place to another | extended | ✓ | — | — | — | ✓ | ✓ | ✓ |
| `find_contacts` | find a contact | extended | — | — | — | ✓ | — | — | — |
| `focus_window` | bring a window forward | extended | — | — | — | — | ✓ | ✓ | ✓ |
| `heart_rate` | read heart rate | extended | — | — | ✓ | — | — | — | — |
| `list_events` | list calendar events | extended | ✓ | — | — | ✓ | — | — | — |
| `list_windows` | list open windows | extended | — | — | — | — | ✓ | ✓ | ✓ |
| `lock_screen` | lock the screen | extended | ✓ | — | — | — | ✓ | ✓ | ✓ |
| `media` | play, pause, skip | extended | ✓ | — | — | — | ✓ | ✓ | ✓ |
| `pinch` | pinch to zoom | extended | ✓ | — | — | — | — | — | — |
| `press` | press TV remote buttons | extended | — | ✓ | — | — | — | — | — |
| `read_notices` | read other apps' notifications | extended | ✓ | — | — | — | — | — | — |
| `ring` | ring loud to be found | extended | ✓ | — | — | — | — | — | — |
| `ring_stop` | stop ringing | extended | ✓ | — | — | — | — | — | — |
| `run_command` | run a shell command | extended | — | — | — | — | ✓ | ✓ | ✓ |
| `run_shortcut` | run an Apple Shortcut | extended | — | — | — | ✓ | ✓ | — | — |
| `set_volume` | TV volume up or down | extended | — | ✓ | — | — | — | — | — |
| `steps` | read the step count | extended | — | — | ✓ | — | — | — | — |
| `tap_at` | tap a place, not a button | extended | ✓ | — | — | — | ✓ | ✓ | ✓ |
| `vibrate` | buzz the device | extended | ✓ | — | ✓ | ✓ | — | — | — |
| `wait_for` | wait for text on screen | extended | — | — | — | — | ✓ | ✓ | ✓ |
| `where_am_i` | location and place name | extended | ✓ | — | — | ✓ | — | — | — |
| `zoom` | zoom in a window | extended | — | — | — | — | ✓ | ✓ | ✓ |

1. An iPhone can't act on itself, and can't be a keyboard. So xenon acts on it with the `bluetooth_*` tools, through another device that is its Bluetooth keyboard. That's also how xenon opens an app there: the keyboard presses Home, then taps the app's icon. Only xenon itself is opened from Spotlight instead (Cmd+Space, "xenon", Enter), when another device needs its screen. That's why `open_app`, `tap` and `type` show "—" for the iPhone.

A few things the table doesn't show at a glance:

- **Android** scrolls with `swipe`. `scroll` is for windows on a computer.
- **A TV** has no `tap` or `swipe`. xenon reads its screen with `screen`, types with `type`, and moves around with the remote's buttons (`press`).

**Store builds (coming).** These tools will be left out of a store build altogether: `run_command`, `run_shortcut`. `act_on_notice` asks you before each use.

These will never be used on a store build's own screen, by its own xenon or by your other devices: `do`, `drag`, `focus_window`, `list_windows`, `open_app`, `pinch`, `press`, `press_key`, `screen`, `scroll`, `swipe`, `tap`, `tap_at`, `type`, `wait_for`, `zoom`. The one exception: the Google Play build serves `open_app`, to its own xenon and your other devices, while xenon is open there.

</details>

## Adding a tool

1. Describe it once in the catalogue, at `libxenon/tools/catalogue/<set>/<name>.jsonc`: what it does, its inputs, and the kinds of device it runs on (`platforms`). The folder it sits in, `essential`, `standard` or `extended`, is its set.
2. Do the work in Go, in xenon-core, or in each app. An app tool reaches the app as the event `tool`, and the app answers with `result` (see [`libxenon/bind/apptools.go`](libxenon/bind/apptools.go)).
3. A device offers the tool only where the catalogue lists its kind **and** Go or the app does the work.

## Build and test

You'll need Go 1.27.4 or newer; gomobile for Android and Apple (`go install golang.org/x/mobile/cmd/gomobile@latest`, then `gomobile init`); Docker, for the model server builds; and on a Mac, CMake.

```sh
(cd libxenon && go test -short ./...)
(cd common/generate && go test ./...)
```

Each app builds xenon-core from its `core/` folder:

```sh
core/libxenon/build.sh android   # or apple, or desktop
```

That writes an Android library, an Apple framework, a Windows library or the Linux program into the app beside it. Then the app's own build writes the app's text, icons and look from `common/` into the app.

The parts of xenon's server in `libxenon/cmd/` are plain Go programs. To run your own server, see [where the code is](https://github.com/heyxenon/heyxenon/blob/main/docs/architecture.md#where-the-code-is), and change the addresses in `xenon.jsonc` before you build the apps.

## Releases

A release of xenon-core is a version tag with notes, made by release-please, a tool that writes them from the commit subjects. Each app pins its `core/` folder to the commit it was built and tested with.

## Contributing

Pull requests are welcome: see [CONTRIBUTING.md](CONTRIBUTING.md). If an app needs a change in xenon-core, make that change here first, then move the app's `core/` pin to it. Bugs in xenon-core can be filed here; bugs and ideas for the apps go to the [xenon tracker](https://github.com/heyxenon/heyxenon/issues/new/choose). Please report vulnerabilities privately, as in [SECURITY.md](SECURITY.md).

## Licence

Copyright (C) 2026 Gokul Adethya and Indresh P.

[AGPL-3.0](LICENSE). Third-party licences are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
