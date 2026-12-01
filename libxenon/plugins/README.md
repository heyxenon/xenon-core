# Plugins

A plugin is a small JavaScript program that xenon writes for the person and
keeps on one device. It runs on a schedule, such as every weekday at 8, and
does its work only through that device's own tools, the ones it names.

```js
const state = xenon.call("device_state", {});
if (state.battery < 20) xenon.call("use_device", {device: "phone", tool: "ring"});
```

- **Made by the model.** `write_plugin` saves it, `list_plugins` lists them
  with their code, `remove_plugin` removes one. Writing one on another device
  goes through `use_device`, like every other tool.
- **Off until the person turns it on.** Each app's Plugins page lists the
  plugins, what each can do (its tools), and why its last run failed, with a
  switch and Remove. Writing a plugin again turns it off, since its code
  changed.
- **Runs while xenon runs.** On an iPhone, that is while xenon is open. A run
  stops after two minutes, and a schedule runs at most every 15 minutes, so
  the battery lasts.
- **Kept as files:** `plugins/<name>.json` in the device's folder.

The JS engine is [goja](https://github.com/dop251/goja) and the schedule is a
cron line read by [gronx](https://github.com/adhocore/gronx).

## Calls

| Call | Takes | Answers |
|---|---|---|
| `plugins` | `{}` | `[Plugin]`, by title |
| `plugin.on` | `{"name","on"}` | `{}` |
| `plugin.remove` | `{"name"}` | `{}` |

`Plugin` is `{"name","title","about","when","tools","code","on","problem"?}`. The
event `plugins` carries the same list whenever it changes.
