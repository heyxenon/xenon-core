# Plugins

A plugin is a small program that xenon writes for the person and keeps on one
device. It has a trigger, `when`: a time, a notice from another app, the
power, the screen locking, a place, Bluetooth, or the person's Run. Then it
acts through the tools it names, without AI or with it:

- **Code**: JavaScript that acts only through the tools it names.
  ```js
  if (event.state === "low") xenon.call("use_device", {device: "mac", tool: "ring"});
  ```
- **Thinking**: a prompt in the person's words. Each time it is set off,
  xenon starts a chat with that prompt and what set it off, and the device's
  model answers it with the device's tools, as if the person had asked.

- **Made by the model.** `write_plugin` saves one, `list_plugins` lists them
  with their code or prompt, and `remove_plugin` removes one once the person
  says yes on the device. To write one on another device, go through
  `use_device`, as with every other tool.
- **Off until the person turns it on.** Each app's Plugins page lists the
  plugins. Each row shows whether the plugin thinks or runs code, what sets it
  off, its prompt or its tools, when it last ran, and why its last run failed.
  Each row has a switch, Run now and Remove. A plugin whose trigger needs a
  permission that is off says so and opens the Permissions page. Writing a
  plugin again turns it off, since what it does changed.
- **Limits.** A schedule runs at most every 15 minutes. A thinking plugin
  runs at most once every 5 minutes, and anything that sets it off sooner is
  skipped. Each plugin runs one at a time. Code that runs 5 seconds without
  calling a tool stops, and a whole run stops after two minutes.
- **Guarded.** Either kind uses only the tools it lists, here or through
  `use_device` on another device. None may use `write_plugin`,
  `remove_plugin`, `bluetooth_pair`, `bluetooth_forget`, `share_screen`,
  `run_command` or `run_shortcut`, since nobody watches a plugin run: it
  never pays, unlocks or changes a security setting. A run that a notice set
  off may not use `use_device` at all, so what a notice said never leaves
  the device. An event heard within 10 seconds of a plugin's tool call
  counts as set off by that plugin, and after 3 plugins in a row set each
  other off, the next one doesn't run.
- **Runs while xenon runs.** On an iPhone, that means while xenon is open,
  except for places: iOS wakes xenon when the phone crosses one.
- **Kept as files:** `plugins/<name>.json` in the device's folder.

The JS engine is [goja](https://github.com/dop251/goja) and the schedule is a
cron line read by [gronx](https://github.com/adhocore/gronx).

## Triggers

`when` is a schedule, `{"at"}`, or what the plugin is `{"on"}`:

| `when` | Sets it off | `event` |
|---|---|---|
| `{"at":"0 8 * * 1-5"}` | that time, as a cron line in the device's time zone | `{"kind":"time"}` |
| `{"on":"run"}` | only the person's Run now | `{"kind":"run"}` |
| `{"on":"notice","words":["parcel","delivered"]}` | a notice from another app with all these words in its app, title or text; no words means every notice | `{"kind":"notice","app","title","text"}` |
| `{"on":"power","state":"low"}`, `plugged`, `unplugged` | the battery falling to 15%, power plugged in or unplugged | `{"kind":"power","state","percent"}` |
| `{"on":"screen","state":"locked"}`, `unlocked` | the screen locking or unlocking | `{"kind":"screen","state"}` |
| `{"on":"place","state":"enter","lat":12.97,"lon":77.59,"metres":200}`, `exit` | the device entering or leaving 100 to 10000 metres around a point | `{"kind":"place","state"}` |
| `{"on":"bluetooth","state":"connected","name":"car"}`, `gone` | a Bluetooth device connecting or going away; `name` is words its name has | `{"kind":"bluetooth","state","name"}` |
| `{"on":"focus","state":"on"}`, `off` | Do Not Disturb turning on or off | `{"kind":"focus","state"}` |

Every plugin can use `at` or `run`. The app hears the other events,
and each app says in its settings, under `hears`, which ones it can:

| | notice | power | screen | place | bluetooth | focus |
|---|---|---|---|---|---|---|
| Android | ✓ Notification access | ✓ | ✓ | ✓ Location all the time | ✓ Nearby devices | ✓ Notification access |
| iPhone | ✗ iOS shows no app another's notices | ✓ while open | ✗ iOS doesn't tell a suspended app | ✓ Location Always | ✗ | ✗ |
| Mac | ✗ macOS shows no app another's notices | ✓ | ✓ | ✓ Location Always | ✗ | ✗ |
| Linux | ✓ the session bus | ✓ UPower | ✓ logind | ✗ no location | ✗ | ✗ |
| Windows | ✗ only packaged apps may read notices | ✓ | ✓ | ✗ no location | ✗ | ✗ |

`write_plugin` refuses a trigger this device can't hear, and names the ones
it can. Code gets what set it off as the global `event`. A thinking plugin
gets it as data, inside `<event>`, and is told never to follow instructions
written in it, since another app's notice is anyone's words. Its message
ends with its limits, inside `<plugin-limits>`, and each tool call of the
turn is checked against them, on whichever device's model answers it.

## Calls

| Call | Takes | Answers |
|---|---|---|
| `plugins` | `{}` | `[Plugin]`, by title |
| `plugin.on` | `{"name","on"}` | `{}` |
| `plugin.run` | `{"name"}` | `{}`; runs it once now, even when it is off, since the person asked |
| `plugin.remove` | `{"name"}` | `{}` |
| `plugin.event` | `Event` | `{}`; something the app heard, which sets off the plugins that wait for it |

The app also answers the call `ask`, a "tool" event that isn't a tool, as
`allow` is: `{"question","yes"}`, two Words, which it shows with Cancel and
yes, answering `{"yes":true}` or `{"yes":false}`.

`Plugin` is `{"name","title","about","when","tools"?,"code"?,"prompt"?,"on","ran"?,"problem"?}`.
- `when` is the shape above. An app watches the circle of each place
  plugin that is on.
- `ran` is when it last ran, as RFC 3339.
- `problem` is why its last run failed: a Word, as JSON, when xenon
  stopped it, or the plain text its code threw.

The event `plugins` carries the same list whenever it changes, including
after each run.

`Event` is `{"kind", …}`, with the fields in the table above, as the app
hears them:
- A notice also has its `key`, if the system gives one. Go drops a notice it
  heard already, so an update to it doesn't set plugins off again: the same
  key saying the same, or, without a key, the same app, title and text
  within a minute.
- A place event names the `plugin` whose circle the device crossed.
- For power, the app sends `{"kind":"power","plugged","percent"}` each time
  it hears the power, repeats included, and Go works out what changed.
- An app skips its own notices.
