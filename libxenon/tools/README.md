# tools

The things the model can do on a device: press, open apps, read the calendar, send files, look at a screen, and so on. Each device registers the tools it can run, and serves them to the other devices over MCP at `/mcp` (`serve.go`).

- `catalogue/` lists the tools, in three sets: `essential`, `standard` and `extended`. A model with a small context window gets a smaller set (`toolsFor` in `thinking/config.go`).
- `use_device.go` runs a tool on another device of the network. The tool still runs where the device is, with that device's permissions.
- An app's tool that lacks an access fails with `{"needs":["your calendar"]}`. Go then shows the app's "Needs your OK" card (`permissions/`), and runs the tool again once the person allows it. A Not now keeps xenon from asking again for half an hour, and the model reads why it can't go on.
- The platform parts, such as Android accessibility or Mac events, live in the apps and are reached through `bind`.
- `bluetooth.go` has the tools that press on a device through a Bluetooth keyboard; see [control](../control/README.md).

```sh
go test ./tools/...
```
