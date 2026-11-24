# screen

One device's screen, watched live on others.

## The plan

There are two roles:

- **sharer**: the device whose screen is watched. Any number of devices may watch it.
- **watcher**: the device showing another's screen.

The apps do the pixels: capturing, H.264 encoding and decoding, drawing. Go does everything between
the devices: who is watching, WebRTC, the network.

```
            SHARER (e.g. s26)                                        WATCHER (e.g. mac)
   app                      Go                                   Go                        app
   ───                      ──                                   ──                        ───
 person allows capture
 call("share",on) ────────► Share(true)
                            Sharing=true ──── state ─────────────────────────────────────► shows Watch
                                                                                           person taps Watch
                                                                Watch("s26") ◄──────────── call("watch")
                            serve ◄──────── POST /screen ────── offer
                             count: first watcher?
 encode(true) ◄──────────── told("encode",on)
                             answer ─────── its answer ───────► (connected)
 each frame:
 ShareFrame(h264) ────────► Frame ════════ RTP over UDP ═══════► receive ─────────────────► Host.Frame → decode, draw
                                           (in the tailnet)
                            keyFrames ◄═══ RTCP "lost one" ════ receive: a frame had a gap
 keyFrame() ◄────────────── told("keyframe")
                                                                Unwatch ◄───────────────── call("unwatch")
                             count: last one gone? ◄═ closed ══
 encode(false) ◄─────────── told("encode",off)
 person stops
 call("share",off) ───────► Share(false): closes every watcher ═► unwatched ──────────────► told("unwatched")
```

- `──►` is a call inside one device: app to Go, or Go to the app.
- `POST /screen` is the only HTTP: it swaps WebRTC's "how to reach me" (offer and answer) once per watch.
- `══►` is WebRTC, straight over UDP on the device's tailnet address: no STUN, no mDNS, no local
  interfaces. One connection per watcher, all fed from one track.
- Go reaches the app two ways: `told` (= `Host.Event`, short events) and `shown` (= `Host.Frame`, every
  frame of a watched screen).

## Go

| Name | File | Who calls it | What it does |
|---|---|---|---|
| `New(node, told, shown)` | screen.go | bind, at Start | opens a UDP port on the tailnet address for WebRTC; one H.264 track for this screen |
| `Routes()` | serve.go | bind, at Start | `POST /screen` for the other devices |
| `Share(on)` | share.go | sharer app, `call("share")` | sets `Sharing`; off closes every watcher |
| `Frame(frame, micros)` | share.go | sharer app, `ShareFrame` | one encoded frame to the track, so to every watcher |
| `serve` | serve.go | a watcher's Go, `POST /screen` | `ask` when not sharing, then `count` + `answer` |
| `ask(ctx, watcher)` | serve.go | `serve` | tells the app "asked", waits up to 20 s for it to share or not |
| `giveUp(answered)` | serve.go | `ask`, no answer in time or the watcher gone | tells the app "unasked" once no watcher waits for that ask |
| `unshare` | serve.go | 10 s after the last watcher left | tells the app "unshare" if nobody came back |
| `count(pc)` | serve.go | `serve` | keeps the watcher; the first one asks the app to encode, the last one gone stops it |
| `answer(pc, offer)` | serve.go | `serve` | adds the track to the connection, answers with this device's address |
| `keyFrames(sender)` | serve.go | `answer`, one per watcher | a watcher's "lost one" (PLI, FIR) asks the app for a key frame, at most once every 500 ms |
| `Watch(ctx, device)` | watch.go | watcher app, `call("watch")` | a connection to device's screen; a second Watch of it replaces the first |
| `Unwatch(device)` | watch.go | watcher app, `call("unwatch")` | closes that connection |
| `offer` | watch.go | `Watch` | `POST /screen` with the offer, sets the answer; 20 s for a device that can't be reached |
| `receive` | watch.go | WebRTC, on the track | rebuilds frames from packets to `shown`; asks for a key frame after a gap |
| `unwatched` | watch.go | the connection closing or failing | forgets it and tells the app "unwatched" |

## The apps

| Event or call | Direction | Android | Mac |
|---|---|---|---|
| `call("share", {"on":…})` | app → Go | `XenonService.share` / `unshared`, after Android's capture dialog | `XenonApp.share`, after Screen Recording is allowed and capture started |
| `ShareFrame(frame, micros)` | app → Go | `Encoder.share` (MediaCodec) | `Sharing.compress` (VideoToolbox) |
| `"asked"` `{"device":…}` | Go → app | `XenonService.ask`: Android's capture question at once while xenon is in front, else a notification that opens it; Cancel → `refuse` | `XenonApp.share(true)`: shares once Screen Recording is allowed, else asks for it and answers no |
| `"unasked"` | Go → app | `XenonService.event`: cancels the ask's notification and forgets the ask | nothing: the Mac answers at once |
| `"unshare"` | Go → app | `XenonService.unshare` | `XenonApp.share(false)` |
| `"encode"` `{"on":…}` | Go → app | `Share.encode` | `Sharing.encode` |
| `"keyframe"` | Go → app | `Share.keyFrame` | `Sharing.keyFrame` |
| `call("watch")` / `call("unwatch")` | app → Go | `Picture.kt`, `Control.kt` | `Control.swift` |
| `Host.Frame(device, frame)` | Go → app | `XenonService.frame` → `Player` (MediaCodec) | `Device.frame` → `Player` (AVSampleBufferDisplayLayer) |
| `"unwatched"` `{"device":…}` | Go → app | `XenonService` drops `watching` | `XenonApp` drops `watched` |

The iPhone watches but can't share yet.

- Frames are H.264 in Annex B, both ways. Both encoders send a key frame at least every 2 s. A still
  screen gives no new frames, so a new watcher would wait: Android repeats the last frame every
  100 ms, and the Mac sends its last picture again as a key frame when asked.

## Watch on demand

Watch shows on every Android and Mac, sharing or not. One that isn't sharing is asked:

```
 WATCHER Go                  SHARER Go                                  SHARER app
 offer ── POST /screen ────► serve → ask: not sharing
                              told("asked", {"device":"mac"}) ────────► Android: capture question (or a notification)
                              waits up to 20 s                           Mac: starts capturing, if allowed
                              Share(true) ◄──────────────────────────── call("share", on)    or  call("share", off): no
 (waits up to 20 s) ◄──────── count + answer   or   403 "It didn't share its screen."
                              no answer, no watcher still waiting:
                              told("unasked") ─────────────────────────► takes the question down
                              ...
                              last watcher gone, 10 s, nobody back:
                              told("unshare") ─────────────────────────► stops capturing → call("share", off)
```

- A share ends 10 s after its last watcher leaves, however it began. The wait keeps a watcher that
  comes straight back, as one whose window turned, from being asked again.
- Android asks before every capture (Android 14), and only over an app in front: hence the notification.
- With xenon's Accessibility on (Presser), Android's question is answered by Presser itself: xenon comes
  up, Share screen is tapped, xenon goes back, and nobody needs to be at the phone.
- When Presser can't find Share screen within 5 s, it closes the question and shares from its own
  screenshots instead (`Shots`): Android allows one every 333 ms, so about 3 pictures a second, drawn
  into the same encoder. Nothing changes in Go or for the watcher.

## A lost packet

```
watcher's pion: packet 1234 missing
   │
   ├─① NACK "resend 1234" ═══► sharer's pion resends it from its buffer
   │                            (pion's default NACK, inside ReadRTCP in keyFrames)
   │
   └─② still no whole frame after 200 ms (receive)
        PLI "lost the picture" ═══► keyFrames → told("keyframe") → the app's next frame is a key frame
```

- Most H.264 frames only say what changed since the one before. Once one is missing, the rest can't
  be built on, so the picture needs a key frame: a whole one.
- `keyFrames` must keep reading RTCP even for what it ignores (reports, NACKs): pion resends only
  while someone reads.
- Until that key frame comes, `receive` holds the last good picture and drops the frames in between:
  drawn on a picture the watcher doesn't have, they would show as noise.
- FIR is the older way to say PLI; both ask for a key frame.
- A key frame is many times a delta's size, and a watcher still losing packets asks on every frame:
  each watcher's asks reach the app at most once every 500 ms, the first at once, the rest as one at
  the end of the wait. None is dropped, so the picture always comes back.
- One watcher's loss gives every watcher the key frame, since they share one encoder.
