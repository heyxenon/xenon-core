# libxenon

The Go library behind every xenon app. It joins the device to the network, keeps the chats, runs the model and the tools, presses on other devices and shares screens. The apps only draw and do what the OS requires.

| Folder | What it does |
|---|---|
| `bind/` | the one door the apps use: `Call(name, json)` in, `Host.Event(topic, json)` out |
| `network/` | the device on the xenon network, and what devices tell each other ([README](network/README.md)) |
| `chats/` | chats shared by all devices, and which device answers ([README](chats/README.md)) |
| `thinking/` | the model, cloud or local ([README](thinking/README.md)) |
| `providers/` | signing in with a subscription instead of a key ([README](providers/README.md)) |
| `tools/` | the tools the model calls, and the ones a device serves to the others ([README](tools/README.md)) |
| `permissions/` | asking the person for what the OS hasn't allowed xenon yet, when a tool needs it |
| `control/` | one device pressing on another ([README](control/README.md)) |
| `screen/` | watching and sharing screens ([README](screen/README.md)) |
| `plugins/` | small programs the model writes, set off by a time, a notice, a place and more ([README](plugins/README.md)) |
| `files/` | listing a device's files and sending them to another device |
| `cmd/` | the programs: `xenon-stdio` and `xenon-c` host the library for desktop, `xenon-join` and `xenon-relay` run on the server |
| `internal/` | helpers no app needs to see |

`xenon.jsonc` holds the settings the apps ship with.

Build for an app with `./build.sh android`, `apple` or `desktop`. Android and Apple produce a library with gomobile, Windows a C library, and Linux a `xenon-stdio` process.

```sh
go test ./...
```
