# tools

The things the model can do on a device: press, open apps, read the calendar, send files, look at a screen, and so on. Each device registers the tools it can run, and serves them to the other devices over MCP at `/mcp` (`serve.go`).

- `catalogue/` lists the tools, in three sets: `essential`, `standard` and `extended`. A model with a small context window gets a smaller set (`toolsFor` in `thinking/config.go`).
- `use_device.go` runs a tool on another device of the network. The tool still runs where the device is, with that device's permissions.
- An app's tool that lacks an access fails with `{"needs":["your calendar"]}`. Go then shows the app's "Needs your OK" card (`permissions/`), and runs the tool again once the person allows it. xenon waits 2 minutes for an answer. A Not now keeps xenon from asking again for half an hour, or until xenon restarts, and the model reads why it can't go on.
- The platform parts, such as Android accessibility or Mac events, live in the apps and are reached through `bind`.
- `skills.go` keeps the skills the model writes about apps, one `SKILL.md` per skill in `skills/<app>/<skill>/`, in ADK's skill format. App and skill names are lower-case words joined by hyphens, so a name can't reach outside the skills folder.
- `bluetooth.go` has the tools that press on a device through a Bluetooth keyboard; see [control](../control/README.md).
- A store build (`-tags store`) serves no tool that acts on its own device, to anyone: none marked `"acts"` (but the Bluetooth ones, which act on another device, and those marked `"inStore"`, such as `open_app`), `"sees"` or `"notInStore"`. A store Mac serves none of its app's tools, as each acts on the Mac itself. It asks the person before each call of a tool marked `"asksInStore"`. No build serves another xenon app of its own device ([network](../network/README.md#host-and-origin)).

```sh
go test ./tools/...
```

## Hands

The tools that act on a screen (`tap`, `tap_at`, `drag`, `type`, `press_key`, `scroll`, `swipe`, `zoom`, `pinch`, `press`, `do`, `open_app`, `focus_window`, `bluetooth_tap`, `bluetooth_swipe`, `bluetooth_type` and `bluetooth_key`) keep one contract on every platform:

1. **Target.** They act on the window of the latest screen, never on one of xenon's own. If another window is in front, they bring the target forward, or stop with "nothing was done".
2. **Ladder.** They try the ways the OS offers in order, such as typing through the keyboard, then setting the text, then pasting. The next way is tried only when the field read back the same as before over a second and a half, so slow apps never get the text twice.
3. **Look.** They return the settled screen: elements and a picture. A part of the look that fails goes in `screen_error`; it never fails an action that is done.
4. **One shape:**

```json
{"did": "Typed “cats”", "checked": "the field holds “cats”", "in_front": "…", "elements": ["e1 …"], "picture": {…}, "screen_error": "…"}
```

A failure is one sentence: whether anything was done, what was tried, and what to try next.

Their catalogue entries say `"acts": true`, and Go runs one of them at a time per screen, whoever calls: this device's model, another device's, a plugin (`oneActor` in `server.go`). A Bluetooth tool's screen is its paired device's. A stopped call waits up to 3 seconds for the app to answer, which it does once it has stopped and let go of held keys and buttons, so the next one doesn't act over it.

### Checking the contract

These cases show whether a platform keeps the contract. They are OS behaviour, so only a real device shows it: run them before a release on one device per platform, asked from a phone's chat so the calls go through `use_device`, not in CI.

1. `screen` returns a picture, even when the elements can't be read.
2. `type` into a search field that refuses to have its text set (YouTube on Android): `checked` shows the text.
3. `type` while a xenon window is in front: the text lands in the target, or the result says nothing was done.
4. `type` with `clear` replaces the text; Notepad's text, saved, is in the file.
5. `tap` on a ref says whether the screen changed.
6. `tap` on a stale ref fails with "nothing was done" and "read the screen again".
7. Two callers' drags land one after the other, never mixed.
8. `tap_at` and `drag` on a canvas (Paint) draw, and return a picture of the result.
9. A stopped long drag leaves no button held: the next `tap_at` works.
10. A look that fails is in `screen_error`, and the action still reports what it did.
