# control

One device pressing on another.

## The plan

There are three roles:

- **controller**: the device whose person is pressing.
- **target**: the device being pressed on.
- **buddy**: a device acting as the target's Bluetooth keyboard and mouse, for a target that can't press on itself (an iPhone).

The four ways a press reaches the target:

```
controller ──socket──► target                      it presses on itself (Android Accessibility, Mac CGEvent)
controller ──socket──► buddy ──Bluetooth──► target  it can't (iPhone)
controller = buddy ───────────Bluetooth──► target  no socket
controller = target                                 no socket: presses on itself
```

- **`Input` (`input.go`)** is the one language between devices.
  - x and y are 0..1 of the target's real screen, and keys go by name.
  - It's sent as JSON over one open connection. There's no binary encoding.
- **The controller** turns its own events into `Input`. It removes its own letterbox bars first, because only it knows where the picture sits in its window.
- **The pressing device** keeps one controller at a time (`ControlledBy`), then presses on itself or translates for Bluetooth. Which one is a single "is the target me?" check.
- **Radio** is the app's Bluetooth code: `Radio.kt` on Android phones and watches, `Radio.Linux.cs`
  and `Radio.Windows.cs` on the desktop, `Keyboard.swift` and `Bell.swift` on the Mac. Go can't reach
  Bluetooth, so it gives the app small orders (`Op`): show, link, send these bytes, unlink, ring, know.
  The app decides nothing.
  - Android and the Mac are classic Bluetooth keyboards; Linux and Windows are Bluetooth LE ones (HID
    over GATT), since each keeps the classic keyboard ports for itself.
  - Windows can't be an iPhone's: it won't name an app's Bluetooth LE keyboard, and iPhones list only
    named ones.

| Platform | Keyboard | Doorbell | Listens for doorbells |
|---|---|---|---|
| Android phone | from Android 9 | yes | from Android 12 |
| Wear OS watch | where its Bluetooth has the HID device profile | yes | from Wear OS 4 |
| Linux | yes | yes | |
| Windows | not for an iPhone | yes | |
| Mac | yes | yes | |
| iPhone | | | yes |
| Apple Watch | | | (it only asks) |

- **No rotation in State.** An iPhone maps the absolute pointer's 0..1 to its screen as the person sees it, upright or turned (tested). A touchscreen keyboard gives iPhones that pointer: the Android, Wear OS and Linux keyboards are touchscreens too. The Mac's is a keyboard and mouse only, so on an iPhone it taps roughly: the iPhone speeds the mouse up on fast moves and the screen's turn swaps its range.

## Who presses

```
Controller.Control(target)
└─ route (route.go), from every device's state
   ├─ someone presses on target now ──► "phone is pressing on iphone now"
   ├─ nothing can ────────────────────► "nothing can press on iphone now"
   └─ tries, in order; the first that works wins
      1. the target, if it presses on itself ── socket ──► its serve   (this device: local, no socket)
      2. this device, as the target's buddy ──► local, no socket
      3. its other buddies, the linked one first: race, the first to answer wins ── socket ──► its serve

serve (far end) or local (this device)
└─ open: take ── busy ──► "Another device is pressing here now."
   └─ press(Input{}): links Bluetooth, or checks the Presser ── fails ──► refuses; the next try goes on
      └─ each Input ──► press, until Release, stopControl, the socket closes, 15 s without pongs, or 64 behind
         └─ letGo: every key and finger up, unlink, ControlledBy = ""
```

- **Self press**: the device that presses is this one, on itself (`self`, its Presser) or as the target's
  buddy (`Press`, Bluetooth). `local` does it with no socket; `Press` and `Release` find it in `selfPresses`.
- **Pings**: both ends of a socket ping every 5 s and close after 10 s without an answer. tsnet alone
  notices a device that dropped off only after about two hours, and a buddy would hold keys down that long.
- **Idle link**: a buddy unlinks after 2 minutes without a press, so the target has its own keyboard back;
  the next press links again.
- **Quit**: the app stopping releases every target, and the buddy unlinks and closes its pairings file.

## The target

Every device on the network is the same person's, so a controller takes control with no one asked.
The target always shows who controls it, with Stop:

| Event or call | Direction | What it is |
|---|---|---|
| `ControlledBy` in this device's state | Go → app | the device controlling this one now: show "Controlled by mac" with Stop |
| `call("stopControl", {})` | app → Go | that Stop: ends the control, and stops each keyboard pressing here |
| `stopped` on a row of the `control` view | Go → app | a keyboard stopped here: show it with Allow |
| `call("allowControl", {"device":"mac"})` | app → Go | that Allow: the keyboard may press here again |
| `"released"` `{"target":"tv","why":"nothing can press on tv now"}` | Go → app, on the controller | control the tool `share_screen` asked for didn't start, and why; without `why`, control that had started ended |

## Pairing and linking

xenon pairs nothing. The person pairs a keyboard once in the iPhone's Bluetooth settings, as with any
keyboard; every keyboard stays shown (`show`) for that while xenon runs.

1. **Doorbell secrets**: a device that listens for doorbells (`listens` in its state: an iPhone, or an
   Android phone from Android 12, `Bells.kt`) fetches a secret from every doorbell of the network
   (`GET /bell/iphone`, served to it only) and keeps them in its keychain. An iPhone says `listens`
   only while its Bluetooth is allowed and on, and `noBluetooth` while xenon isn't allowed it, so a
   keyboard says what to allow rather than that xenon isn't open.
2. **Know**: a keyboard that also serves a doorbell rings each listener it holds a secret for and isn't
   paired with yet (`Buddy.Learn`). Each ring goes out over one Bluetooth pairing, so the device that
   answers with the right signature is the one on the other end: the radio keeps that pairing under its
   network name, and `control.db` that this is its keyboard. A device that doesn't answer is asked again
   after 10 minutes, then twice as long after each miss, up to once a day, since each ask wakes an iPhone.
3. **Link** comes with the first press: any other keyboard linked to the target lets go first (`POST
   /unlink/iphone`), as an iPhone takes one keyboard link at a time; then the buddy pages it. If the
   link doesn't come up it fails, saying what to do: Android's radio gives up after 10 s, the Mac's and
   the desktop's after 30 s, and a controller on another device stops waiting after 40 s. A bond gone
   from the radio drops the pairing, which Learn finds again.¹
4. **Send** writes reports while linked. **Unlink** after 2 minutes idle lets go; the bond stays.

### Stop and Allow

An iPhone can't refuse a paired keyboard, so the keyboard refuses itself.

- **Stop** on the iPhone (its banner, Live Activity or notification) ends the control and adds each
  keyboard pressing there to `stoppedFor` in its state, kept in its `control.db` across restarts.
- **The keyboard** checks it in `Buddy.Press`, which every press and link goes through, and fails with
  `bluetooth.stopped_on`; the bluetooth tools check it too, before they wake or show the iPhone. A
  keyboard keeps the last `stoppedFor` it heard in its own `control.db`, for while xenon on the iPhone
  is paused and tells nothing.
- **Allow** next to the stopped keyboard, in the iPhone's banner or under "Controls this iPhone" on its
  devices page, takes it off `stoppedFor`; the keyboard presses again at once.

### Learning a bond

A keyboard can't tell from its Bluetooth bonds which one is which device of the network, so it asks
through the doorbell, and only the device that holds the doorbell's secret can answer.

- **Who runs it**: every change of peers (`Node.OnPeers`, `bind.learnBells`) runs `LearnBells` on a
  listener and `Learn` on a keyboard. Both look only at peers this device has a live link to
  (`Node.Linked()`), as a peer's state is fresh only then.
- **The secret**: the listener fetches it from every online doorbell on each run. The doorbell makes
  it the first time and returns the same one after, so the keychain is written only when it changes.
- **The ask**: `Learn` rings `know` for each listener it isn't paired with yet. A miss is logged and
  asked again after 10 minutes, then twice as long each time, up to a day. A timer runs `Learn` again
  when the soonest wait ends, as no change of peers may come then. Runs take turns, so none is lost.
- **A new network name**: a device that rejoins under a new name (`iphone` to `iphone-2`) has no
  secret at any doorbell under it. Its next run fetches one per doorbell under the new name, and each
  keyboard's next ask learns the bond under that name. A doorbell whose `control.db` is reset gives
  out a new secret the same way.
- **Restarts**: `control.db` (pairings and secrets made) and the listener's kept secrets stay; the
  waits are in memory, so a restarted keyboard asks again at once.

Errors a person or the model can see:

| Word | Means |
|---|---|
| `bluetooth.not_listening` | this doorbell has no secret for that device yet: xenon there never fetched one under its current name. Open xenon there once. |
| `bluetooth.no_keyboard` | no keyboard of the network has learned a bond with that device: pair one in its Bluetooth settings, then wait for the ask. |
| `bluetooth.keyboard_offline` | a keyboard learned the bond, but it's offline now. |
| `bluetooth.not_paired` | a press came to a keyboard that isn't paired with that device. |
| `bluetooth.stopped_on` | that device's person pressed Stop on this keyboard; it presses there again once they allow it there. |

### On the iPhone

Pair the keyboard once in Settings › Bluetooth, then turn on Full Keyboard Access (Settings ›
Accessibility › Keyboards), so the keyboard can move through and press controls by keys. Both are
iOS settings and stay across restarts, as do the doorbell secrets in xenon's keychain. A locked
iPhone can't be opened by keys.

¹ On Linux the iPhone counts as linked once it subscribes to the reports of a keyboard served afresh
for the link, because its audio link also counts as connected and BlueZ keeps a bonded iPhone's old
subscription.

## Control view

`ViewOf` (`view.go`) builds each device's two lists from everyone's State; the apps only draw them,
with one line on how to pair.

- **Controls this device** (`controlling`): its buddies, with who is pressing through each now.
- **This device controls** (`controlled`): the devices it is the buddy of.

## hid.go

The Bluetooth keyboard, mouse and touch part; treat it like vendor code. The descriptor bytes, the waits and the mouse spans are measured on real targets, so leave them as they are.

| Name | In | Out |
|---|---|---|
| `descriptor(touch)` | `false` / `true` | the bytes shown to the target when pairing: keyboard + mouse + media keys, and with touch also a touchscreen + absolute pointer with a wheel. Changing it means pairing again. |
| `typed(text)` | `"Ab"` | `[2 0 0 …] [2 0 4 …] [2 0 0 …] [0 0 0 …] [0 0 5 …] [0 0 0 …]` (Shift, Shift+A, Shift, all up, b, all up), all keyboard id 1 |
| | `"é"` | error `can't type “é”` |
| `held.key(Key)` | `{ctrl down}` `{c down}` `{c up}` `{ctrl up}` | `[1 0 0 …]` `[1 0 6 …]` `[1 0 0 …]` `[0 0 0 …]`, which is Ctrl+C |
| | `{home down}` | media id 3, `[0x23 0x02]` |
| | `{volumeUp down}` | media id 3, `[0xe9 0x00]` |
| | `{f5 down}` | `[0 0 0x3e …]`, F1 to F12 being keys 0x3a to 0x45 |
| | `{f13 down}` | error `no key named "f13"` |
| `handOn(touch, platform)` | `true, android` | finger on a touchscreen |
| | `true, ios` | absolute pointer (AssistiveTouch) |
| | `false, ios` | mouse, 302×537 units across the screen (Android 352×764) |
| `hand.pointed(x, y, buttons)` | finger: `0.5, 0.25, 1` | touch id 4, `[3 0x00 0x40 0x00 0x20]` (down at 16384, 8192 of 32767) |
| | pointer: `0.5, 0.25, 1` | pointer id 5: `[0 0x00 0x40 0x00 0x20 0]` to move there, 80 ms, then `[1 …]` to press, 8 ms. An iPhone presses and lets go where the pointer already is, so a press or a lift always moves first, and a press that rests before it moves doesn't drag. |
| | pointer: where it is, as it is | nothing: an iPhone scrolls only by wheel turns close together, so nothing goes between them |
| | pointer held, to `0.5, 0.27` | glides there in steps of at most 256 units, 8 ms apart: `[1 0x00 0x40 0xda 0x20 0]` … `[1 0x00 0x40 0x8f 0x22 0]`. A held pointer that jumps doesn't drag as a finger does. |
| | mouse: `0.5, 0.25, 1` | 50 × `[0 -127 -127 0]` to the corner, 8 steps like `[0 19 17 0]` to 151, 134, then `[1 0 0 0]` left down |
| `hand.wheeled(pixels)` | `-100` | mouse id 2, `[buttons 0 0 -2]`: 2 notches down, 40 pixels a notch, the rest kept for next time |
| | pointer: `-100` | pointer id 5, `[buttons x x y y 2]`: an iPhone scrolls only by the wheel of the pointer it shows, and its content follows the wheel, so the sign flips |
| `hand.released()` | — | `cleared`, plus lifting the finger or pointer if it's down |
| `cleared` | — | everything up: keyboard, mouse buttons, media |
| waits | — | 15 ms after each key, 1 s after connecting, 8 ms per mouse step, held pointer step or pointer press, 80 ms per other pointer report. Shorter waits drop input. |

A keyboard report is 8 bytes: `[modifiers, 0, up to six keys]`.
- Modifier bits: 1 is Ctrl, 2 Shift, 4 Alt, 8 Cmd.
- Keys: a=4 … z=29, 1=30 … 0=39, enter=40.
- Text is typed as a US keyboard would type it.
- A finger or a pen is the left button held while it's down. One finger at a time: Bluetooth touch
  presses only finger 0, while a target that presses on itself takes several fingers at once.
- A mouse can't tell where it is, so it goes back to the top-left corner on its first move and whenever a button goes down, then counts from there.

## The Bluetooth tools

For a device that can't press on itself, such as an iPhone, the model presses through a keyboard of
the network with Go tools (`tools/bluetooth.go`) on every device:

| Tool | Takes | Does |
|---|---|---|
| `bluetooth_status` | | each paired device: its keyboard, online, linked, controlled by |
| `bluetooth_tap` | `device`, `x`, `y`, `seconds`? | a finger down and up, 0 to 1000 across and down |
| `bluetooth_swipe` | `device`, `from_x`, `from_y`, `to_x`, `to_y` | a finger down, 8 moves, up |
| `bluetooth_type` | `device`, `text` | `{"text"}` |
| `bluetooth_key` | `device`, `key` | each modifier and the key down, then up in reverse, e.g. `ctrl+a` |

- Each press shows the device's screen here first if it isn't (`share_screen`'s watch), then returns
  it as a picture one second after the press (`screen.Picture`), so the model can act, look and act
  again; `"screen"` says why when there is none.

## Bringing an iPhone up by its keyboard

An iPhone shows its screen only through a broadcast someone starts on it, and iOS pauses xenon there
once it isn't in front, taking it off the network. A doorbell and its Bluetooth keyboard bring both back
(`bind/broadcast.go`) whenever another device needs xenon there: to watch it, as `share_screen` and
every press do, or to think, when the iPhone answers for it.

```
share_screen or a bluetooth_* press on iphone (needs a keyboard of the network), or hand it a chat
├─ xenon there isn't in front
│  ├─ it doesn't answer (no link) ──► ring each doorbell, nearest first ──► xenon, woken, answers
│  │  └─ none answers ──► "open xenon on iphone" (a chat isn't held up)
│  └─ a keyboard: Cmd+Space, "xenon", Enter ──► xenon in front within 15 s, or "may be locked"
└─ a watch asks for frames ──► xenon offers iOS's broadcast sheet ──► state "offering" ──► tap Start Sharing ──► the picture
```

Without a keyboard of the network, watching does none of this; only a chat still rings the doorbells.

- **The doorbell** is a small Bluetooth LE service any device that can serve one runs while xenon
  does (`Doorbell.kt`, `Doorbell.Linux.cs`, `Doorbell.Windows.cs`, `Bell.swift`); its state says
  `doorbell`. xenon on the iPhone (`Doorbell.swift`) subscribes to every doorbell nearby, and iOS
  wakes it for every ring, even after ending it to free memory. A doorbell whose link drops before
  the listener subscribed, as one beside an encrypted keyboard asks to pair, isn't connected to again
  while xenon runs, so nobody is asked to pair over and over.
- **Its trust is a secret per doorbell and listener** (`bell.go`), made the first time the listener
  fetches it and dropped once the doorbell leaves the network or stops serving. The app checks rings
  with it even before Go is up. Each ring, `"<number> <signature>"`, is signed for the iPhone, and so
  is its answer; the iPhone ignores any other ring, or one no later than that doorbell's last, so a
  stranger's doorbell can neither ring it nor keep its own out. Neither names the iPhone.
- **Ring** (`Buddy.Ring`, `POST /ring/{target}` on another device) takes no control. Doorbells ring
  nearest first (`Doorbells`): this device, then the iPhone's keyboards, then the rest, until one is
  answered; xenon, awake, comes back on the network. iOS lets no app come to the front by itself, so
  a keyboard, when the iPhone has one, opens it.
- **Opening it** goes through Spotlight: Cmd+Space, "xenon", Enter, which needs no pointer and finds
  xenon wherever its icon is. The keyboard lets go after, so the model on the iPhone, which presses
  next, can take control. Start Sharing sits just below the middle of the sheet; the pointer that
  taps it needs AssistiveTouch on.
- **Waits** follow the network (`Node.Changed`): xenon's `front` and `offering` states. Only
  Spotlight sliding down and finding xenon are timed, 500 ms each.
- **An iPhone watching itself,** for its own model's tools, has its own broadcast's frames, with no
  connection. Its keyboard then goes Home, so typing lands in other apps, not in xenon's chat, and the
  broadcast keeps xenon running behind them. The model opens apps by tapping their icons there.
- Pressing asks no one: the device is the same person's, and the person paired it. A store build never
  presses on itself, but its own agent may press on it through a keyboard on another device.
- None of them but `bluetooth_status` runs while the device the model runs on is locked.
- Pressing takes control of the device through `Controller.Control`, as a person does, unless this
  device controls it already, and lets go when the turn ends, or 2 minutes after the tools last
  pressed, so a few presses in a row don't connect Bluetooth again each time (`bind/holds.go`). The
  person pressing on it takes it over; a controller gone offline is let go of by the pings.
