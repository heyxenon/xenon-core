# screen

One device's screen, watched live on others.

## The plan

There are two roles:

- **sharer**: the device whose screen is watched. Any number of devices may watch it.
- **watcher**: the device showing another's screen.

The apps do the pixels: capturing, H.264 encoding and decoding, drawing. Go does everything between
the devices: who is watching, WebRTC, the network.

```
            SHARER (e.g. phone)                                      WATCHER (e.g. mac)
   app                      Go                                   Go                        app
   ───                      ──                                   ──                        ───
                                                                                           person taps See screen
                                                                Watch("phone") ◄────────── call("watch")
                            serve ◄──────── POST /screen ────── offer
                             count: first watcher?
 encode(true) ◄──────────── told("encode",on)
 starts capturing            answer ─────── its answer ───────► (connected)
 each frame:
 ShareFrame(h264) ────────► Frame ════════ RTP over UDP ═══════► receive ─────────────────► Host.Frame → decode, draw
                                           (in the tailnet)
                            keyFrames ◄═══ RTCP "lost one" ════ receive: a frame had a gap
 keyFrame() ◄────────────── told("keyframe")
                                                                Unwatch ◄───────────────── call("unwatch")
                             uncount: last one gone? ◄═ closed ═
                             10 s, nobody back?
 encode(false) ◄─────────── told("encode",off)
 stops capturing
 person taps Stop
 call("stopShowing") ─────► StopShowing: closes every watcher ═► unwatched ───────────────► told("unwatched")
```

- `──►` is a call inside one device: app to Go, or Go to the app.
- `POST /screen` swaps WebRTC's "how to reach me" (offer and answer) once per watch, and `POST /screen/stopped` tells a watcher why the sharer ended it. Everything else is WebRTC.
- `══►` is WebRTC, straight over UDP on the device's tailnet address: no STUN, no mDNS, no local
  interfaces. One connection per watcher, all fed from one track.
- Go reaches the app two ways: `told` (= `Host.Event`, short events) and `shown` (= `Host.Frame`, every
  frame of a watched screen).

## Go

| Name | File | Who calls it | What it does |
|---|---|---|---|
| `New(node, told, shown)` | screen.go | bind, at Start | opens two UDP ports on the tailnet address for WebRTC, one to watch and one to share, as two devices may watch each other; one H.264 track for this screen |
| `Routes(mux)` | serve.go | bind, at Start | adds `POST /screen` and `POST /screen/stopped` for the other devices |
| `Close()` | share.go | bind, at Stop | ends every watch of this screen and every screen this device watches |
| `StopShowing(why)` | share.go | sharer app, `call("stopShowing")` | closes every watcher, first telling each why when the app couldn't capture; a device may watch again |
| `Frame(frame, micros)` | share.go | sharer app, `ShareFrame` | one encoded frame to the track, so to every watcher |
| `serve` | serve.go | a watcher's Go, `POST /screen` | `count` + `answer` |
| `count(pc, watcher)` | share.go | `serve` | keeps the watcher and tells the app "watchers"; the first one asks the app to encode; once connected, it asks for a key frame |
| `uncount(pc)` | share.go | the connection closing or failing | forgets the watcher and tells the app "watchers"; the last one gone stops the encoding 10 s later, unless one came back |
| `answer(pc, offer)` | share.go | `serve` | adds the track to the connection, answers with this device's address |
| `estimated(id, bitrate)` | share.go | WebRTC's congestion control, as a watcher's connection is measured | keeps that watcher's estimate and tells the app the new aim when it moved 10 % or more |
| `keyFrames(sender)` | share.go | `answer`, one per watcher | a watcher's "lost one" (PLI, FIR) asks the app for a key frame, at most once every 500 ms |
| `Watch(ctx, device, size)` | watch.go | watcher app, `call("watch")` | a connection to device's screen, saying the largest picture this device shows; a second Watch of it replaces the first |
| `WatchShown(ctx, device, size)` | watch.go | the tool share_screen | `Watch`, returning once the first frame shows, or with why the watch ended first |
| `Unwatch(device)` | watch.go | watcher app, `call("unwatch")` | closes that connection |
| `watchOwn` / `unwatchOwn` | own.go | `WatchShown` / `Unwatch` of this device's own name | its own screen for its model's tools: the app encodes as for a watcher, and `Frame` keeps its frames for `Picture`, with no connection |
| `Picture(ctx, device)` | picture.go | the tools share_screen and `bluetooth_*` | asks device for a key frame and decodes it in Go (hi264), as a JPEG at most 1024 on its long side, quality 70; "not shown" when this device doesn't watch it |
| `offer` | watch.go | `Watch` | `POST /screen` with the offer, sets the answer; 20 s for a device that can't be reached |
| `receive` | watch.go | WebRTC, on the track | rebuilds frames from packets to `shown`, each once a later packet is in, or 50 ms after its last one on a still screen; asks for a key frame at the start and after a gap |
| `unwatched` | watch.go | the connection closing or failing | forgets it and tells the app "unwatched", saying why when it failed |
| `stopped` | serve.go | a sharer's Go, `POST /screen/stopped` | ends the watch of that device with the reason it sent |

## The apps

| Event or call | Direction | What the app does |
|---|---|---|
| `"encode"` `{"on":…,"bitrate":…,"size":…}` | Go → app | on: start capturing (Android: Accessibility screenshots, or its capture prompt) and encoding, or retune to a new bitrate and size; off: stop both |
| `ShareFrame(frame, micros)` | app → Go | each encoded frame while encoding |
| `"keyframe"` | Go → app | make the next frame a key frame |
| `"watchers"` `{"devices":[…]}` | Go → app | who watches this screen now, by label and sorted: show "Showing this phone on My Mac" with Stop while any does |
| `call("stopShowing", {})` | app → Go | that Stop: ends every watch |
| `call("stopShowing", {"why"})` | app → Go | capturing failed, e.g. without Screen Recording: ends every watch, and each watcher hears why |
| `call("watch", {"device","size"})` / `call("unwatch", {"device"})` | app → Go | open and close another device's screen; `size` is the long side of the largest picture this device shows, in pixels |
| `Host.Frame(device, frame)` | Go → app | decode and draw it |
| `"unwatched"` `{"device":…,"error":…}` | Go → app | the watch ended, with `error` when the other device stopped answering or couldn't capture; when `watch` failed, its error says why |

An iPhone shares through its broadcast extension, which only its person, or its Bluetooth keyboard, starts.

- Frames are H.264 in Annex B, both ways. Both encoders send a key frame at least every 2 s. A still
  screen gives no new frames, so each watcher asks for a key frame once connected: Android repeats
  the last frame every 100 ms, and the Mac sends its last picture again as a key frame when asked.
- A frame is let out only once a packet after it has come in, and a still screen sends no next
  packet. So a frame whose last packet came 50 ms ago is let out anyway. Not at once, so that a lost
  packet's resend can still take its place.

## Who can be watched

Every device on the network is the same person's, so any of them can watch any other, and no one is
asked. The watched device always shows who watches, with Stop:

```
Watch("phone") ──► POST /screen on phone
├─ phone can't be reached in 20 s ────────► error
└─ phone answers ─────────────────────────► count + answer ──► picture once its app captures
   └─ first watcher ──► "encode" on ──► the app captures
      ├─ Mac, Windows, Linux with the portal's token ──► at once
      └─ Android ──► Accessibility screenshots, else its capture prompt, or a notification when xenon is behind
last watcher gone ──► 10 s, nobody back ──► "encode" off ──► the app stops capturing
```

- The 10 s wait keeps a watcher that comes straight back, as one whose window turned, from costing
  another capture prompt on Android.
- A device that drops off without a word, as when its app is killed or its network goes, counts as
  gone once nothing has come from it for 8 s, so neither side waits on it for long.

## Quality

Quality is automatic: there is no picker.

- **Bitrate:** Google's congestion control (pion's `gcc`) measures each watcher's connection from the
  watcher's reports of when each packet arrived. One encoder feeds every watcher, so `encode` asks for
  the lowest estimate among them: 8 Mbps at first, between 0.5 and 20. A change under 10 % isn't told.
- **Pacing:** pion's pacer sends each frame's packets at that rate, not all at once. A key frame is
  many times a delta's size; sent at once, it overflows the queue of a link slower than the sender's,
  such as a home router's, and its lost tail costs another key frame.
- **Size:** each watcher says the long side of the largest picture it shows. `encode` carries the
  largest of them, or no `size` when none said, and the app captures at its largest size that fits:
  Android 2560, 1920, 1280, 960 or 640; Apple 1920, 1280, 960 or 640.

## A lost packet

```
watcher's pion: packet 1234 missing
   │
   ├─① NACK "resend 1234", every 20 ms until it comes ═══► sharer's pion resends it from its buffer
   │                            (pion's NACK, inside ReadRTCP in keyFrames)
   │
   └─② still no whole frame after 1 s (receive)
        PLI "lost the picture" ═══► keyFrames → told("keyframe") → the app's next frame is a key frame
```

- Most H.264 frames only say what changed since the one before. Once one is missing, the rest can't
  be built on, so the picture needs a key frame: a whole one.
- `keyFrames` must keep reading RTCP even for what it ignores (reports, NACKs): pion resends only
  while someone reads.
- A resend goes on the stream's own SSRC, not RTX: pion's congestion control sends only on a
  stream's own SSRC, so it would drop every RTX resend and count its number as lost. SRTP's replay
  window is as wide as the resend buffer, 4096 packets, since a resend comes after newer packets.
- 1 s covers a resend over Wi-Fi, which holds packets back for 100 ms and more, even behind a paced
  key frame.
- Until that key frame comes, `receive` holds the last good picture and drops the frames in between:
  drawn on a picture the watcher doesn't have, they would show as grey noise.
- `chain` tells a loss from the packet numbers: a small frame can be lost whole, leaving only a gap
  between frames. A key frame counts only from its start, its SPS: a screen's key frame comes in
  several slices, and one that lost its first ones still looks like a key frame.
- FIR is the older way to say PLI; both ask for a key frame.
- A key frame is many times a delta's size, and paced over a slow link it takes a while to come. A
  watcher asks once and again only after 1 s, not on every frame it can't draw meanwhile: those
  asks would pile key frames onto the link, each delaying the next, so the picture never came back.
- Each watcher's asks reach the app at most once every 500 ms, the first at once, the rest as one at
  the end of the wait. None is dropped, so the picture always comes back.
- One watcher's loss gives every watcher the key frame, since they share one encoder.

## The tool share_screen

The model shows screens with one Go tool, `share_screen {"device"?, "on"?, "control"?, "stop"?}`
(`tools/screens.go`): `device` is the screen to show and `on` the device to show it on, both the
device the model runs on when left out.

```
share_screen(device: mac, on: tv) on the phone
└─ the phone runs share_screen(device: mac) on the tv, which does the rest
   └─ the tv's app hears "watchOpened" {"device":"mac","control":false}, then WatchShown(mac)
      └─ with control, Control(mac), as for "control"
```

- It returns once the first frame shows, so a screen that couldn't be captured fails with the
  sharer's reason. One not shown within a minute stays open, as its person may still be answering a
  prompt to share it.
- With `stop` and another `device`, the device it shows on stops showing it, and lets go of it.
- With `stop` and neither `device` nor `on`, it ends every watch of this screen.

| Event or call | Direction | What the app does |
|---|---|---|
| `"watchOpened"` `{"device":"mac","control":true}` | Go → app | opens the watch view of that device, which Go is about to start; frames follow as for `watch` |
