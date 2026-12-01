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
- **Radio** is the app's Bluetooth code: `Radio.kt` on Android, `Radio.Linux.cs` and `Radio.Windows.cs` on the desktop. Go can't reach Bluetooth, so it gives the app small orders: pair, link, send these bytes, unlink, forget. The app decides nothing.
  - Android is a classic Bluetooth keyboard; Linux and Windows are Bluetooth LE ones (HID over GATT), since each keeps the classic keyboard ports for itself.
  - A Mac can't be one for an iPhone. macOS 27 takes no keyboard class of device (the private
    `setClassOfDevice:forTimeInterval:` succeeds, and the class reads back 0), so an iPhone pairs with
    it as a computer and refuses its HID control channel (L2CAP 0x11: 0xe00002bc). CoreBluetooth won't
    serve HID over LE either: adding service 0x1812 fails with CBErrorDomain 8, "The specified UUID is
    not allowed for this operation." A Mac's Control view says so instead of offering Pair.
  - Each pairs the same way: it shows itself as a keyboard, and the target's person taps it in the target's Bluetooth settings, so nobody types a name and each side asks once.
  - Windows is one for Android, Linux and Windows only: it won't name an app's Bluetooth LE keyboard, and iPhones, iPads and Fire TVs list only named ones (`canBeKeyboard`, `view.go`).
- **No rotation in State.** An iPhone maps the absolute pointer's 0..1 to its screen as the person sees it, upright or turned (tested). Pair iPhones with touch for that pointer. The mouse lands only roughly, because the iPhone speeds it up on fast moves and the screen's turn swaps its range, so it's a fallback.

## Who presses

```
Controller.Control(target)
└─ route (route.go), from every device's state
   ├─ someone presses on target now ──► "s26 is pressing on iphone now"
   ├─ nothing can ────────────────────► "nothing can press on iphone now"
   └─ tries, in order; the first that works wins
      1. the target, if it presses on itself ── socket ──► its serve   (this device: local, no socket)
      2. this device, as the target's buddy ──► local, no socket
      3. its other buddies, the linked one first: race, the first to answer wins ── socket ──► its serve

serve (far end) or local (this device)
└─ serve only: not the target, nor paired with it ──► "This device isn't paired with iphone."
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
- **Stop**: the app stopping releases every target, and the buddy unlinks and closes its pairings file.

## The target

Every device on the network is the same person's, so a controller takes control with no one asked.
The target always shows who controls it, with Stop:

| Event or call | Direction | What it is |
|---|---|---|
| `ControlledBy` in this device's state | Go → app | the device controlling this one now: show "Controlled by mac" with Stop |
| `call("stopControl", {})` | app → Go | that Stop: ends the control |
| `"released"` `{"target":"tv","why":"nothing can press on tv now"}` | Go → app, on the controller | control the tool `share_screen` asked for didn't start, and why; without `why`, control that had started ended |

## Pairing and linking

Who pages whom, and what is kept:

1. **Pair** is the person's tap in Devices, never the model's; one runs at a time. The iPhone asks its
   buddy (`POST /pair/iphone`). The buddy drops any bond it had with it, shows itself as a keyboard, and
   takes the device that pairs from its own Bluetooth settings within 2 minutes: one prompt on each.
   Only a pairing the iPhone starts makes it take the buddy as a keyboard; one the buddy starts
   leaves its HID channels refused (seen on the SE).
2. The buddy keeps two things: in `control.db`, that it is iphone's keyboard; in its radio, which bond
   is "iphone" (BlueZ's alias on Linux, the address on Android).
3. **Link** comes with the first press: the buddy pages the iPhone once and opens the keyboard's control
   then interrupt channels on that page (Linux waits for the iPhone to connect). No second page: one
   while a pairing is pending asks for a code again. After 30 s it fails, saying what to do.
   On Linux the iPhone is linked once it subscribes to the reports of a keyboard served afresh for the
   link, since its audio link counts as connected too and BlueZ keeps a bonded iPhone's subscription.
4. **Send** writes reports while the interrupt channel is open. **Unlink** after 2 minutes idle closes
   the channels; the bond stays. **Forget** removes the bond and the record.

## Control view

`ViewOf` (`view.go`) builds each device's two lists from everyone's State; the apps only draw them.

- **Controls this device** (`controlling`): its paired buddies, with who is pressing through each now;
  also every online buddy that can be its keyboard.
- **This device controls** (`controlled`): the devices it is the buddy of; for a buddy, also every online
  device whose keyboard it can be.
- An iPhone or iPad with no paired buddy gets the hint "Pair at least one."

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

For a device that can't run xenon, such as a TV or a tablet, the model pairs a device of the
network as its Bluetooth keyboard, mouse and touchscreen, then presses on it, with Go tools
(`tools/bluetooth.go`) on Android, Macs, Windows and Linux. A device that can't be a keyboard, such as
a Mac, presses through one of the network that is:

| Tool | Takes | Does |
|---|---|---|
| `bluetooth_status` | | each paired device: its keyboard, online, linked, controlled by |
| `bluetooth_tap` | `device`, `x`, `y`, `seconds`? | a finger down and up, 0 to 1000 across and down |
| `bluetooth_swipe` | `device`, `from_x`, `from_y`, `to_x`, `to_y` | a finger down, 8 moves, up |
| `bluetooth_type` | `device`, `text` | `{"text"}` |
| `bluetooth_key` | `device`, `key` | each modifier and the key down, then up in reverse, e.g. `ctrl+a` |
| `bluetooth_forget` | `device`, `via`? | `Buddy.Forget`, here or on `via` |

- Each press shows the device's screen here first if it isn't (`share_screen`'s watch), then returns
  it as a picture one second after the press (`screen.Picture`), so the model can act, look and act
  again; `"screen"` says why when there is none.

## Bringing an iPhone up by its keyboard

An iPhone shows its screen only through a broadcast someone starts on it, and iOS pauses xenon there
once it isn't in front, taking it off the network. Its Bluetooth keyboard brings both back
(`bind/broadcast.go`) whenever another device needs xenon there: to watch it, as `share_screen` and
every press do, or to think, when the iPhone answers for it.

```
watch iphone, or hand it a chat
├─ xenon there doesn't answer (no link)
│  ├─ a keyboard serves a doorbell ──► Ring ──► xenon, woken, shows a notification and writes the ring back
│  │  └─ Globe+N: Notification Center ──► tap its notification ──► xenon in front within 15 s, or "may be locked"
│  └─ none does ──► "open xenon on iphone", at once (a chat isn't held up)
└─ watch asks for frames ──► xenon offers iOS's broadcast sheet ──► state "offering" ──► tap Start Sharing ──► the picture
```

- **The doorbell** is a small Bluetooth LE service an Android keyboard serves beside its keys
  (`Doorbell.kt`) once it is someone's keyboard, from its start and whenever Bluetooth turns on; its
  state says `doorbell`. xenon on the iPhone (`Doorbell.swift`) subscribes to every doorbell nearby,
  and iOS wakes it for every ring, even after ending it to free memory.
- **Its trust is a secret per pairing** (`bell.go`): the keyboard makes one the first time it is
  needed and keeps it when the pairing is made again. The iPhone's Go fetches it once the keyboard
  lists the iPhone among its pairings (`GET /bell/{target}`, served to that device only), drops it
  once the keyboard no longer does, and keeps it in the keychain (`doorbells`), where the app checks
  rings with it, even before Go is up. Each ring, `"<number> <signature>"`, is signed for the
  iPhone, and so is its answer; the iPhone ignores any other ring, or one no later than the last, so
  a stranger's doorbell can neither ring it nor keep its own keyboard's out. Neither names the iPhone.
- **Ring** (`Buddy.Ring`, `POST /ring/{target}` on another keyboard) takes no control. It returns
  once the iPhone writes its signed answer back: its notification shows, "pixel-10 wants to use this
  iPhone", as iOS lets no app come to the front by itself.
- **Opening it** goes through Notification Center, which Globe+N opens (the consumer key 0x29D), so
  a Focus that holds the banner back doesn't matter. The iPhone answers a ring only once its
  notification is there. The pointer taps the top notification, xenon's, or the summary a Focus
  holds it in and then xenon's below it; the keyboard lets go after, so the model on the iPhone,
  which presses next, can take control. Start Sharing sits just below the middle of the sheet. The
  pointer needs AssistiveTouch on.
- **Waits** follow the network (`Node.Changed`): xenon's `front` and `offering` states. Only
  Notification Center sliding down is a timer.
- **An iPhone watching itself,** for its own model's tools, has its own broadcast's frames, with no
  connection. Its keyboard then goes Home, so typing lands in other apps, not in xenon's chat, and the
  broadcast keeps xenon running behind them. The model opens apps by tapping their icons there.
- Pressing asks no one: the device is the same person's, and the pairing was accepted on both.
- None of them but `bluetooth_status` runs while the device the model runs on is locked.
- Pressing takes control of the device through `Controller.Control`, as a person does, unless this
  device controls it already, and lets go 2 minutes after the tools last pressed, so a few presses
  in a row don't connect Bluetooth again each time.
