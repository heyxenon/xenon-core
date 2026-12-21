# bind

The one door every app uses to reach the Go code. Everything crosses as JSON strings, so the same calls work through gomobile (Android, Apple), the C library (Windows) and a separate process (Linux).

- The app calls `New` with its settings, then `Start`, and `Stop` when it ends.
- `Call(name, args)` takes JSON and answers JSON or an error. The calls are listed beside the feature that owns them, such as [chats](../chats/README.md) and [plugins](../plugins/README.md).
- Events reach the app through `Host.Event(topic, body)`, on a background thread.
- The app also gives Go a few things only it can do, such as pressing on its own screen or Bluetooth (`interfaces.go`).

Calls that no feature's README lists:

| Call | Takes | Answers |
|---|---|---|
| `endpoint.presets` | `{}` | the servers the Model page offers to fill in, such as Ollama and LM Studio |
| `endpoint.models` | `{"name"?,"url","protocol","key"?}` | the models that server lists, or none |
| `endpoint.add` | `{"name"?,"url","protocol","model"?,"key"?}` | `{"provider","model","name"}`; checks the server, then keeps it and its key |
| `source.remove` | `{"id"}` | `{}`; removes a way to answer from `sources`, except the one in use |
| `lending` | `{}` | `{"on"}`: whether this device lends the model it runs to the person's other devices; on unless turned off |
| `lending.set` | `{"on"}` | `{}`; turns lending on or off, and tells the other devices at once |
| `need.answer` | `{"id","allow"}` | `{}`; the person's answer to the card in the event `need` |
| `set` | some fields of this device's state, such as `{"label":"My Mac"}` | `{}`; changes only those fields |
| `devices.add` | `{"code"}` | `{}`; adds the device showing that code to this network |
| `devices.remove` | `{"device"}` | `{}`; takes that device off this network |
| `network.delete` | `{}` | `{}` once the person says yes to the `ask` card `leave.delete_sure`; deletes the network, every device of it and the person's account, and each device hears "removed". Fails with `leave.delete_kept` on no, `leave.delete_couldnt` when the server can't |
| `report` | `{"answer","note"}` | `{}`; sends xenon an answer the person reported, with their note, only when they press Send; fails with `chat.report_not_sent` |

A server without a name is named after its host. An empty `key` keeps the one saved for that server, and an empty `model` takes the first one the server lists. Calls that need the network fail with the word `devices.not_joined` until the device has joined.

When the person stops a turn while the app runs one of its own tools, the app hears the event `cancel_tool` `{"id"}` and stops that call.

`bind` mostly wires the other packages together; the logic lives in them. The tests in `bindtest/` and `*_test.go` run a device in-process.

```sh
go test ./bind/...
```
