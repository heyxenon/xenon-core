# control

One device pressing on another.

## The plan

There are three roles:

- **controller**: the device whose person is pressing.
- **target**: the device being pressed on.
- **buddy**: a device acting as the target's Bluetooth keyboard and mouse, for a target that can't press on itself (an iPhone).

```
case 1:  controller ──Input──► buddy: hid.go → Radio ──Bluetooth──► target (just its OS)
case 2:  controller ──Input──► target: its app presses on itself (Android accessibility, Mac CGEvent)
```

- **`Input` (`input.go`)** is the one language between devices.
  - x and y are 0..1 of the target's real screen, and keys go by name.
  - It's sent as JSON over one open connection. There's no binary encoding.
- **The controller** turns its own events into `Input`. It removes its own letterbox bars first, because only it knows where the picture sits in its window.
- **The pressing device** takes the input, keeps one controller at a time, and sets `ControlledBy`. Then it presses on itself (case 2) or translates for Bluetooth (case 1). Which one is a single "is the target me?" check.
- **Radio** is the app's Bluetooth code: `Radio.kt` on Android, `Radio.swift` on Mac. Go can't reach Bluetooth, so it gives the app small orders: pair, connect, send these bytes, disconnect, forget. The app decides nothing.
- **No rotation in State.** An iPhone maps the absolute pointer's 0..1 to its screen as the person sees it, upright or turned (tested). Pair iPhones with touch for that pointer. The mouse lands only roughly, because the iPhone speeds it up on fast moves and the screen's turn swaps its range, so it's a fallback.

## Who presses

```
Controller.Control(target)
  Route (network/control.go): to = [target, if it presses itself] + its buddies, the linked one first
  target first? ── start([target]) ── fails ──► start(buddies)                     self press first
start(to)
  this device in to? ── local: no socket ── fails ──► the others in to             self press
  else race(to): dial them all, the first to answer wins ──► socket ──► its serve
serve (far end) or local (this device): the same steps
  take ──► press = self (target is me) | Press (as its buddy) ──► press(Input{}) ──► each Input ──► letGo
```

- **Self press** is the device that presses being this one: on itself (`self`, its Presser) or as the
  target's buddy (`Press`, Bluetooth). `local` does it with no socket; `Press` and `Release` find it in `own`.
- **`take`** claims the presser for one controller (`ControlledBy`); a second hears it is busy.
- **`press(Input{})`** presses nothing: it links the Bluetooth keyboard, or fails when the Presser is
  off, so a device that can't press refuses before control starts and the next one is tried.
- **`letGo`** lets go of every key and finger, drops the link and frees `ControlledBy`.

## hid.go

The Bluetooth keyboard, mouse and touch part; treat it like vendor code. The descriptor bytes, the waits and the mouse spans are measured on real targets, so leave them as they are.

| Name | In | Out |
|---|---|---|
| `descriptor(touch)` | `false` / `true` | the bytes shown to the target when pairing: keyboard + mouse + media keys, and with touch also a touchscreen + absolute pointer. Changing it means pairing again. |
| `typed(text)` | `"Ab"` | `[2 0 0 …] [2 0 4 …] [2 0 0 …] [0 0 0 …] [0 0 5 …] [0 0 0 …]` (Shift, Shift+A, Shift, all up, b, all up), all keyboard id 1 |
| | `"é"` | error `can't type “é”` |
| `held.key(Key)` | `{ctrl down}` `{c down}` `{c up}` `{ctrl up}` | `[1 0 0 …]` `[1 0 6 …]` `[1 0 0 …]` `[0 0 0 …]`, which is Ctrl+C |
| | `{home down}` | media id 3, `[0x23 0x02]` |
| | `{f13 down}` | error `no key named "f13"` |
| `handOn(touch, platform)` | `true, android` | finger on a touchscreen |
| | `true, ios` | absolute pointer (AssistiveTouch) |
| | `false, ios` | mouse, 302×537 units across the screen (Android 352×764) |
| `hand.pointed(x, y, buttons)` | finger: `0.5, 0.25, 1` | touch id 4, `[3 0x00 0x40 0x00 0x20]` (down at 16384, 8192 of 32767) |
| | pointer: `0.5, 0.25, 1` | pointer id 5: `[0 0x00 0x40 0x00 0x20]` to move there, then `[1 …]` to press, 80 ms after each. An iPhone presses where the pointer already is, so a press always moves first. |
| | mouse: `0.5, 0.25, 1` | 50 × `[0 -127 -127 0]` to the corner, 8 steps like `[0 19 17 0]` to 151, 134, then `[1 0 0 0]` left down |
| `hand.wheeled(pixels)` | `-100` | mouse id 2, `[buttons 0 0 -2]`: 2 notches down, 40 pixels a notch, the rest kept for next time |
| `hand.released()` | — | `cleared`, plus lifting the finger or pointer if it's down |
| `cleared` | — | everything up: keyboard, mouse buttons, media |
| waits | — | 15 ms after each key, 1 s after connecting, 8 ms per mouse step, 80 ms per pointer report. Shorter waits drop input. |

A keyboard report is 8 bytes: `[modifiers, 0, up to six keys]`.
- Modifier bits: 1 is Ctrl, 2 Shift, 4 Alt, 8 Cmd.
- Keys: a=4 … z=29, 1=30 … 0=39, enter=40.
- Text is typed as a US keyboard would type it.
- A finger or a pen is the left button held while it's down. One finger at a time.
- A mouse can't tell where it is, so it goes back to the top-left corner on its first move and whenever a button goes down, then counts from there.
