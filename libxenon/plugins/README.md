# Plugins

A plugin is a small program that xenon writes for the person and keeps on one
device. It has triggers, `when`: a time, a notice from another app, the
power, the screen locking, a place, Bluetooth, the person's Run, or the
person answering the plugin's own notice. Then it acts through the tools it
names, without AI or with it:

- **Code**: JavaScript that acts only through the tools it names.
  ```js
  if (event.kind === "reply") xenon.call("ring", {});
  else xenon.call("notify", {title: "Drink water", text: "Time for a glass.", buttons: ["Done"]});
  ```
- **Thinking**: a prompt in the person's words. Each time it is set off,
  xenon starts a chat with that prompt and what set it off, and the device's
  model answers it with the device's tools, as if the person had asked.

- **Made by the model.** `write_plugin` saves one, `list_plugins` lists them
  with their code or prompt, and `remove_plugin` removes one once the person
  says yes on the device. To write one on another device, go through
  `use_device`, as with every other tool.
- **Off until the person turns it on.** Each app's Plugins page lists the
  plugins of every device, each under its device, with a Pause all switch
  that stops every plugin on every device; a device away hears of it once
  it is back, and the latest change wins. Each row shows whether the plugin
  thinks or runs code, what sets it off, its prompt or its tools, when it
  last ran, and why its last run failed. Each row has a switch, Run now and
  Remove, and opening it shows its last 50 runs, each ran, skipped, failed
  or refused, with the tools it used. A plugin whose trigger needs a
  permission that is off says so and opens the Permissions page. Writing a
  plugin again turns it off, since what it does changed.
- **Limits.** A schedule runs at most every 15 minutes. A thinking plugin
  runs at most once every 5 minutes, and anything that sets it off sooner is
  skipped. Each plugin runs one at a time. Code that runs 5 seconds without
  calling a tool stops, and a whole run stops after two minutes.
- **Guarded.** Nobody watches a plugin run, so:
  - Either kind uses only the tools it lists, here or through `use_device`
    on another device.
  - None may use `write_plugin`, `remove_plugin`, `share_screen`,
    `run_command` or `run_shortcut`, so a plugin never pays, unlocks or
    changes a security setting.
  - A run that a notice set off stays on this device: no `use_device`, no
    `send_files` and no signal to another device, and the same goes for a
    run that its signal sets off here. A thinking plugin that a notice set
    off thinks only with this device's own model; if another device's model
    answers this one's chats, the run fails and its problem says why. So
    what a notice said never leaves the device.
  - An event heard within 10 seconds of a plugin's tool call counts as set
    off by that plugin, and after 3 plugins in a row set each other off,
    the next one doesn't run.
- **Runs while xenon runs.** On an iPhone, that means while xenon is open,
  except for places: iOS wakes xenon when the phone crosses one. So a plugin
  set off only by schedules, written on an iPhone, moves to a device that
  keeps time: an Android phone that is online, or else a computer. No copy
  stays on the iPhone. It runs there, with that device's tools, and reaches
  the iPhone through `use_device`. If no such device is online, the plugin
  stays on the iPhone and runs only while xenon is open.
- **On time.** Go looks for schedules every minute while it runs, and when
  it starts, back to when each plugin last ran, so a schedule it slept
  through still runs once. Android sleeps in Doze, so the app also sets an
  exact alarm for `plugins.next` and calls `plugins.due` when it rings,
  starting Go if it must. A run more than 2 minutes after its time is kept
  as late.
- **Keeps its own things.** Code has `xenon.storage`: `get(key)`, which is
  undefined for a key never set, `set(key, value)` for any JSON value, and
  `remove(key)`. What a run stores is kept once the run succeeds. Each
  plugin keeps up to 1 MB, which only it reads and which goes when it is
  removed; writing it again keeps it. If what it kept isn't JSON any more,
  it starts again empty, and that run's problem says so; any other trouble
  reading it fails the run.
- **Kept as files** in the device's folder: each plugin in
  `plugins/<name>/plugin.json`, with what it stores in `storage.json` and
  its runs in `runs.json` beside it, and Pause all in `plugins/paused.json`.

A store build (`-tags store`) keeps plugins, code too. They reach only the tools it serves, and it
serves none that act on its own device; the Bluetooth tools still act on another device. A plugin there
is turned on only from its own device's app, with `reviewed` still its review, never from another
device's Plugins page, and Run now waits until it is on.

The JS engine is [goja](https://github.com/dop251/goja) and the schedule is a
cron line read by [gronx](https://github.com/adhocore/gronx).

## Triggers

`when` lists up to 4 triggers, any of which sets the plugin off, such as
`[{"at":"0 */2 * * *"},{"on":"reply"}]`. Each is a schedule, `{"at"}`, or
what the plugin is `{"on"}`:

| Trigger | Sets it off | `event` |
|---|---|---|
| `{"at":"0 8 * * 1-5"}` | that time, as a cron line in the device's time zone | `{"kind":"time"}` |
| `{"on":"run"}` | only the person's Run now | `{"kind":"run"}` |
| `{"on":"reply"}` | the person answering a notice this plugin posted | `{"kind":"reply","button"?,"text"?}` |
| `{"on":"signal","name":"leaving-home"}` | a signal whose name has those words, from a plugin or the model on any device, a Shortcut or another app | `{"kind":"signal","name","text"?,"from"}` |
| `{"on":"notice","words":["parcel","out for delivery"],"app":"amazon","from":"mom"}` | a notice from another app whose title or text has all these words and phrases, from an app and a sender whose names have those words; none of them means every notice | `{"kind":"notice","app","from"?,"category"?,"title","text"}` |
| `{"on":"notice_removed", …}` | the same, as the notice goes away | the same, with `"kind":"notice_removed"` |
| `{"on":"presence","state":"came","name":"mac"}`, `went` | one of the person's devices coming online or going away, once that has lasted 30 seconds, so a device that drops and comes straight back sets nothing off; `name` is words its name has | `{"kind":"presence","state","name"}` |
| `{"on":"power","state":"low","below"?}`, `okay`, `plugged`, `unplugged` | the battery falling to 15%, or to `below` percent, unplugged, or climbing back past 15%, power plugged in or unplugged | `{"kind":"power","state","percent"}` |
| `{"on":"motion"}` | the device starting to move after lying still | `{"kind":"motion"}` |
| `{"on":"screen","state":"locked"}`, `unlocked` | the screen locking or unlocking | `{"kind":"screen","state"}` |
| `{"on":"place","state":"enter","lat":12.97,"lon":77.59,"metres":200}`, `exit` | the device entering or leaving 100 to 10000 metres around a point; one place per plugin | `{"kind":"place","state"}` |
| `{"on":"bluetooth","state":"connected","name":"car"}`, `gone` | a Bluetooth device connecting or going away; `name` is words its name has | `{"kind":"bluetooth","state","name"}` |
| `{"on":"focus","state":"on"}`, `off` | Do Not Disturb turning on or off | `{"kind":"focus","state"}` |

Words match in any case, with or without accents; a phrase's words must be
side by side. A notice's sender is its `from`, or its title when the app
doesn't say. `category` is one of `message`, `call`, `missed`, `email`,
`event`, `alarm`, `reminder` or `other`; it isn't `kind`, which every event
has for what it is.

Every plugin can use `at`, `run`, `reply`, `signal` or `presence`. The app
hears the other events, and each app says in its settings, under `hears`,
which ones it can, and under `noticeReply` whether its notices can show a
reply box:

| | notice | notice_removed | power | screen | place | bluetooth | focus | motion | reply box |
|---|---|---|---|---|---|---|---|---|---|
| Android | ✓ Notification access, with `from` and `category` | ✓ | ✓ | ✓ | ✓ Location all the time | ✓ Nearby devices | ✓ Notification access | ✓ the significant-motion sensor | ✓ |
| iPhone | ✗ iOS shows no app another's notices | ✗ | ✓ while open | ✗ iOS doesn't tell a suspended app | ✓ Location Always | ✗ | ✗ | ✗ | ✓ |
| Mac | ✗ macOS shows no app another's notices | ✗ | ✓ | ✓ | ✓ Location Always | ✗ | ✗ | ✗ | ✓ |
| Linux | ✓ the session bus, with `category` | ✗ the bus doesn't say | ✓ UPower | ✓ logind | ✗ no location | ✗ | ✗ | ✗ | only where the notification server offers inline reply, such as KDE, not GNOME |
| Windows | ✗ only packaged apps may read notices | ✗ | ✓ | ✓ | ✗ no location | ✗ | ✗ | ✗ | ✓ toasts |

## Notices

The tool `notify` posts a notice on the device: `{title, text, buttons?,
reply?}`, with up to 3 buttons and a reply box whose hint is `reply`, and
answers `{"notice": its ID}`. A device whose app can't show a reply box
refuses `reply`. Posted by a plugin, the person's answer sets
off that plugin's `reply` trigger with the button they pressed or the text
they typed. Posted from a chat, through `use_device` too, it gets no answer
back. A plugin's notice shows on the device the plugin lives on, even when
another device's model answers a plugin that thinks: that device posts it
here through `POST /plugins/{name}/notices`, and a reply drafted for
`xenon.ask` through `POST /plugins/{name}/drafts`, `{"key","text"}`.

`write_plugin` refuses a trigger this device can't hear, and names the ones
it can. Code gets what set it off as the global `event`. A thinking plugin
gets it as data, inside `<event>`, and is told never to follow instructions
written in it, since another app's notice is anyone's words. Its message
ends with its limits, inside `<plugin-limits>`, and each tool call of the
turn is checked against them, on whichever device's model answers it.

## Asking the model from code

Code can have the model think with `xenon.ask(text, {see?: "notice", then?:
"reply"})`, which answers `{"asked": true}` at once. Like a plugin that
thinks, a plugin asks at most once every 5 minutes, and an ask sooner
answers `{"asked": false}`. The model answers in a turn of its own that may
use only `notify`, so its answer comes as one notice. With `see: "notice"`
it also sees the notice that set the plugin off; with `then: "reply"` it
drafts a reply to that notice, which xenon shows as a notice with Send and
sends with `act_on_notice` only when the person taps it, within an hour. A
Send after that hour posts a notice that says so; after xenon restarts, the
reply is gone and its Send does nothing. The plugin lists `notify`, and
`act_on_notice` to reply.

## Signals

The tool `signal` sends `{name, device?, text?}` to a device's plugins, this
one's when `device` is left out; code has `xenon.signal(name, {device?,
text?})` for the same, and lists `signal` among its tools. A signal from a
plugin counts as one more in its chain, on whichever device hears it, so
plugins that signal each other stop after 3. A run that a notice set off
signals only its own device, and the runs its signal sets off keep to that
device too, so what the notice said stays there. `signal` isn't reached
through `use_device`, since it takes a device itself. A plugin that thinks
on another device's model signals its own device when it names none.
A signal from another device carries its place in a chain, `hop`, and
whether a notice set it off, `fromNotice`, as that device says: the
person's own devices are trusted for both. `from` is the device that sent
it, or what on this one did:
- **iPhone and Mac:** the Shortcuts action Tell xenon, with a name and
  text, from `shortcut`.
- **Android:** another app's broadcast `dev.xenon.SIGNAL` (`dev.xenon.play.SIGNAL` to the Play build) with the extras
  `name` and `text`, from that app's package when Android names it, or
  else `app`.
- **Linux and Windows:** `Xenon.Desktop signal <name> [text]`, from
  `command_line`.

`list_triggers` lists, for each of the person's devices, its `triggers`
(`at` aside) and its tools, so the model can plan a plugin across devices.
Each device tells its `hears` in its state.

## Calls

| Call | Takes | Answers |
|---|---|---|
| `plugins` | `{}` | `[Plugin]`, by title |
| `plugin.on` | `{"device"?,"name","on","reviewed"?}` | `{}`; `reviewed` is the plugin's `review` from the list the app showed before On, a hash of its code, prompt, tools and triggers |
| `plugin.run` | `{"device"?,"name"}` | `{}`; runs it once now, even when it is off, since the person asked (not in a store build) |
| `plugin.remove` | `{"device"?,"name"}` | `{}` |
| `plugin.event` | `Event` | `{}`; something the app heard, which sets off the plugins that wait for it |
| `plugins.everywhere` | `{}` | `{"paused","devices":[{"device","online","plugins","problem"?}],"problem"?}`, this device first; an away device lists none, a device's `problem`, a Word, says why one online listed none, and the outer `problem`, a Word, says the other devices couldn't be known |
| `plugins.pause` | `{"on"}` | `{}`; Pause all, on every device. Only the person's Run now runs while it is on |
| `plugin.runs` | `{"device"?,"name"}` | `[Ran]`, newest first |
| `plugins.due` | `{}` | `{}`; runs the schedules that came due, as the app's alarm rings, and answers once those runs have ended, or after two minutes, so the app's wake lock covers them |
| `plugin.signal` | `{"name","text"?,"from"}` | `{}`; a signal from a Shortcut, another app or the command line on this device, `from` as above |
| `plugin.answer` | `{"plugin","notice","button"?,"text"?}` | `{}`; the person's answer to a notice, which waits if the plugin is running |

Go can also ask the person a yes/no question through the app: it sends the `tool` event named `ask` with `{"question","yes"}`, both Words.
The app shows the question with Cancel and the yes label, and answers
`{"yes":true}` or `{"yes":false}`.

A call with `device` acts on that device's plugins, through its routes:
`GET /plugins`, `PUT /plugins/{name}/on` with `true` or `false`,
`POST /plugins/{name}/run`, `DELETE /plugins/{name}` and
`GET /plugins/{name}/runs`; a signal goes to `POST /plugins/signal`. Pause
all rides in each device's state, as `pluginsPaused` and `pluginsPausedAt`.

`Ran` is `{"at","trigger","outcome","tools"?,"why"?}`: `trigger` is the
event's kind, `outcome` is ran, late, skipped, failed or refused, and
`why`, a Word, says why it was late, skipped, failed or refused; what a
plugin's code threw is `plugins.why_threw` with it as `why`. Another device
gets that, and a `problem` its code threw, as `plugins.why_kept_here`
instead, so it stays on the plugin's device. A run skipped while all
plugins are paused isn't kept.

The event `plugins.next` is `{"at"}`, when the next schedule of a plugin
that is on comes, as RFC 3339, or `null` when none does. It comes when Go
starts, so an alarm left from before is dropped, and whenever it changes.

`Plugin` is `{"name","title","about","when","tools"?,"code"?,"prompt"?,"on","onSince"?,"ran"?,"problem"?}`.
- `when` is the list above. An app watches the circle of each place
  plugin that is on.
- `onSince` is when it was last turned on, and `ran` when it last ran, as
  RFC 3339.
- `problem` is why its last run failed, a Word as JSON: xenon's own reason,
  or `plugins.why_threw` with what its code threw as `why`, even when that
  text looks like a Word.

The event `plugins` carries the same list, once for each change: whenever
it changes, including after each run, and after a change this device asked
of another one, when the list may be the same, and when a device it is
linked to changes its plugins, so the page shows those too. The app loads
`plugins.everywhere` again each time it hears it. Go asks the app to show a
notice as it asks for a tool, with the event `tool` named `notify`, whose
arguments are `{"id","plugin"?,"title","text","buttons"?,"reply"?}`. The app
shows it with its buttons and reply box and answers `{"posted": true}`, or
`{"posted": false}` when the system won't show it, as when the person turned
xenon's notifications off; then `notify` fails with
`tools.notifications_off_<platform>`, which says how to turn them on, and so
does the run of code that called it. The app calls `plugin.answer` with its
`plugin` and `id` once the person answers, even with no `plugin`: a drafted
reply's notice has none, and its Send still goes to Go. Labels and text may
be Words, as JSON, such as that Send.

`Event` is `{"kind", …}`, with the fields in the table above, as the app
hears them:
- A notice also has its `key`, if the system gives one. Go drops a notice it
  heard already, so an update to it doesn't set plugins off again until it
  is removed: the same key saying the same, or, without a key, the same app,
  title and text within a minute.
- A place event names the `plugin` whose circle the device crossed.
- For power, the app sends `{"kind":"power","plugged","percent"}` each time
  it hears the power, repeats included, and Go works out what changed.
- An app skips its own notices.
