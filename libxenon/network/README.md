# network

This device on the xenon network: a Tailscale node inside the app (tsnet), joined to xenon's own
server (Headscale). Every device of one person is on one network; nothing else can reach them.

## Joining

```
bind.Start
└─ Up: comes back with the keys in Dir
   ├─ joined within joinSeconds ──────────────► Node
   ├─ no internet or no server ───────────────► bind tries again every second
   └─ ErrSignIn: a new device, removed, or signed out elsewhere
      └─ Ask ──► "link" to the app ──► the person signs in ──► Node
Node
├─ Serve(routes) on the peer port (8790), inside the network only
│  ├─ another network's device ───────────────► 403   (WhoIs, in case the server's rules are ever wrong)
│  ├─ GET /state, PUT /state ─────────────────► this package's Routes (serve.go)
│  └─ the other packages' Routes ─────────────► /press/ /pair/ /forget/ /screen /chats /mcp
├─ OnRemoved: the server stops accepting it ──► Forget the keys ──► "removed" ──► the app joins again
└─ Close (keys kept) · Leave (signs out, keys gone) · Forget (keys gone)
```

## State

`State` (`schema.go`) is what a device tells the others about itself: label, kind, platform, and
each feature's fields (control, buddy, model). A feature that has more to tell adds a field there.

```
Serve starts ──► meet: GET /state from each online device, PUT ours to each

SetState(change), on this device
├─ nothing changed ──► stop
└─ changed ──► ring ──────────────────────────► OnPeers here
           └─ tellAll: PUT /state to each online device
                 └─ there: setStateOf ──► ring ──► OnPeers there

OnPeers loop: wakes on a ring, or when tsnet says a device came, went or changed
├─ peers and our own state unchanged ──► nothing
└─ else ──► changed(peers) ──► bind: "peers", "state", "control" to the app
a device goes offline ──► dropGone forgets its state; back online, it tells its own
```

- One ring holds every change since the last wake-up, so a burst of changes wakes OnPeers once.

## Links

Every two devices that are online keep one WebSocket open between them, the link. Whatever one
device has to tell the other goes over it the moment it happens, in order. Calls that ask for
something and wait for the answer stay plain HTTP.

```
tsnet: a device comes online
└─ the device whose name sorts first opens GET /link on the other
   ├─ both send "state", then "chats"
   ├─ each fetches the chat entries it misses (GET /chats/{chat}/events?since=)
   └─ from then on, every change is one message
the link closes ──► the device is offline for xenon ──► dial again while tsnet says it is online
```

| Message | Sent when | Instead of |
|---|---|---|
| `{"kind":"state","state":State}` | the link opens, and whenever this device's state changes | `GET` and `PUT /state` |
| `{"kind":"chats","chats":[Summary]}` | the link opens | `GET /chats`, `POST /chats/pull` |
| `{"kind":"chat","chat","updated"}` | a chat gets new entries | `POST /chats/{chat}/news` |
| `{"kind":"step","chat","parts"}` | a reply is being written | `POST /chats/{chat}/step` |

- One link carries one device's messages in order, so a reply's last words can't arrive after the
  reply itself.
- A device is online for xenon while its link is open, not whenever tsnet last heard from it.

What stays HTTP, because it asks and waits for an answer, or carries a lot:

| Route | Why |
|---|---|
| `GET /chats/{chat}/events?since=` | a chat's entries can be large |
| `POST /chats/{chat}/messages`, `POST /chats/{chat}/stop`, `DELETE /chats/{chat}/queue/{message}` | the device running the chat answers yes or why not |
| `POST /screen` | a WebRTC offer, answered by the device that shares |
| `POST /pair/{target}`, `POST /forget/{target}` | waits for the person on both devices |
| `GET /press/{target}` | its own WebSocket, to a device or through its buddy |
| `/mcp` | the model's tools, in MCP's own protocol |

### Removing a device

`State.Removed` lists the devices this device removed. Every device refuses links and calls from a
device that any device removed. A removed device that comes online and sees itself in a link's
state leaves the network by itself. No server is involved.

`State.DeviceID` is a hash of the device's stable ID (Android's `ANDROID_ID`, a UUID in the Apple
keychain, the Mac's hardware UUID, Windows' `MachineGuid`, Linux's `/etc/machine-id`). When two
devices have the same one, the one that joined earlier counts as removed, so reinstalling xenon
leaves no copy behind.

### Why links

- **All HTTP**, as before: a device can't push, so chats needed a "news" call followed by a "pull",
  replies needed rules for words arriving late, and a device stayed online until tsnet noticed it
  had gone.
- **Everything over the link**, calls too: every call would need an ID to match its answer, its
  own timeout, and a big chat history would hold up everything behind it. That is HTTP, rebuilt.
- **Server-sent events** instead of a WebSocket: they go one way, so two devices would need two
  streams; presses already use a WebSocket, with `github.com/coder/websocket`.

## For the features

| Name | File | What it does |
|---|---|---|
| `URL(device, path)` | server.go | `http://s26:8790/path`, a device's peer server |
| `HTTPClient()` | server.go | calls the other devices through the network |
| `Caller(r)` | server.go | the device that made a request to Serve |
| `ListenPacket()` | server.go | a UDP port on this device's network address, for screen's WebRTC |
| `Proxy()` | proxy.go | a SOCKS5 proxy on 127.0.0.1, for apps not written in Go |
| `Peers()` | peers.go | the other devices, online or not, each with the State it told (empty while offline) |

`Config` (`config.go`) comes from `xenon.json` (`controlUrl`, `joinSeconds`, `peerPort`), except
`Hostname`, `Dir` and the first `State`, which the app sets.
