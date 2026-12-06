# bind

The one door every app uses to reach the Go code. Everything crosses as JSON strings, so the same calls work through gomobile (Android, Apple), the C library (Windows) and a separate process (Linux).

- The app calls `New` with its settings, then `Start`, and `Stop` when it ends.
- `Call(name, args)` takes JSON and answers JSON or an error. The calls are listed beside the feature that owns them, such as [chats](../chats/README.md) and [plugins](../plugins/README.md).
- Events reach the app through `Host.Event(topic, body)`, on a background thread.
- The app also gives Go a few things only it can do, such as pressing on its own screen or Bluetooth (`interfaces.go`).

`bind` mostly wires the other packages together; the logic lives in them. The tests in `bindtest/` and `*_test.go` run a device in-process.

```sh
go test ./bind/...
```
