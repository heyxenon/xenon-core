# libxenon

The Go library behind every xenon app. It joins the device to the network, keeps the chats, runs the model and the tools, presses on other devices and shares screens. The apps only draw and do what the OS requires.

| Folder | What it does |
|---|---|
| `bind/` | the one door the apps use: `Call(name, json)` in, and `Host` out for events, Bluetooth, presses, frames, speech and secrets ([README](bind/README.md)) |
| `network/` | the device on the xenon network, and what devices tell each other ([README](network/README.md)) |
| `chats/` | chats shared by all devices, and which device answers ([README](chats/README.md)) |
| `thinking/` | the model, cloud or local ([README](thinking/README.md), and for a model on the device [local](thinking/local/README.md)) |
| `providers/` | signing in with a subscription instead of a key ([README](providers/README.md)) |
| `tools/` | the tools the model calls, and the ones a device serves to the others ([README](tools/README.md)) |
| `permissions/` | asking the person for what the OS hasn't allowed xenon yet, when a tool needs it |
| `control/` | one device pressing on another ([README](control/README.md)) |
| `screen/` | watching and sharing screens ([README](screen/README.md)) |
| `plugins/` | small programs the model writes, set off by a time, a notice, a place and more ([README](plugins/README.md)) |
| `files/` | listing a device's files and sending them to another device ([README](files/README.md)) |
| `voice/` | talking to xenon out loud: the wake word, the owner's voice, speech to text, speaking the reply, and talking through another device ([README](voice/README.md)) |
| `cmd/` | the programs: `xenon-stdio` and `xenon-c` host the library for desktop, `xenon-join` and `xenon-relay` run on the server ([README](cmd/README.md)) |
| `internal/` | helpers no app needs to see; [update](internal/update/README.md) and [usage](internal/usage/README.md) have READMEs |
| `third_party/` | sherpa-onnx's C header, which the speech code builds against |

`xenon.jsonc` holds the settings the apps ship with.

Build for an app with `./build.sh android`, `apple` or `desktop`; `android-store` and `apple-store` build the store libraries. Android and Apple produce a library with gomobile, Windows a C library, and Linux a `xenon-stdio` process.

```sh
go test -short ./...
```
