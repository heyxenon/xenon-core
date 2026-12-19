# network

This device on the xenon network: a Tailscale node inside the app (tsnet), joined to xenon's own
server (Headscale). Every device of one person is on one network; nothing else can reach them.

## Joining

```
bind.Start
└─ Up: comes back with the keys it kept
   ├─ joined within joinSeconds ──────────────► Node
   ├─ no internet or no server ───────────────► bind tries again every second
   └─ ErrSignIn: a new device, removed, or signed out elsewhere
      └─ Ask ──► "link" to the app ──► the person signs in ──► Node
         └─ no browser: AskCode ──► "code" to the app ──► typed on a device in the network,
            whose Add has cmd/xenon-join sign it in ──► Node
Node
├─ Serve(routes) on the peer port (8790), inside the network only
│  ├─ another network's device ───────────────► 403   (WhoIs, in case the server's rules are ever wrong)
│  ├─ GET /link ──────────────────────────────► this package's Routes (serve.go)
│  └─ the other packages' Routes ─────────────► /press/ /screen /chats /mcp
├─ OnRemoved: the server stops accepting it ──► Forget the keys ──► "removed" ──► the app joins again
├─ Remove(device): cmd/xenon-join deletes another device of this network, which then hears "removed"
└─ Close (keys kept) · SignOut (the server drops the keys) · Forget (keys gone)
```

## State

`State` (`schema.go`) is what a device tells the others about itself: label, kind, platform, and
each feature's fields (control, buddy, model). A feature that has more to tell adds a field there.

```
a link opens ──► each side sends its state
SetState(change) on this device ──► changed? ──► send it on every link, and ring OnPeers here
a link closes ──► forget that device's state, and ring OnPeers
OnPeers: wakes on a ring, or when tsnet says a device came, went or changed
```

- One ring holds every change since the last wake-up, so a burst of changes wakes OnPeers once.

## Links

Every two devices that are online keep one WebSocket open between them, the link (`link.go`). Whatever one
device has to tell the other goes over it the moment it happens, in order. Calls that ask for
something and wait for the answer stay plain HTTP.

```
tsnet: a device comes online (checked every 2 s)
└─ the device whose name sorts first opens GET /link on the other
   ├─ both send "state", then "chats" (OnLink)
   ├─ each fetches the chat entries it misses (GET /chats/{chat}/events?since=)
   └─ from then on, every change is one message
the link closes ──► forget its state and what it runs ──► dial again while tsnet says it is online
```

| Message | Sent when | Instead of |
|---|---|---|
| `{"kind":"state","body":State}` | the link opens, and whenever this device's state changes | `GET` and `PUT /state` |
| `{"kind":"chats","body":[Summary]}` | the link opens | `GET /chats`, and catching up every 2 minutes |
| `{"kind":"chat","body":{"summary","status"}}` | a chat changes | `POST /chats/{chat}/news` |
| `{"kind":"step","body":{"chat","parts"}}` | a reply is being written | `POST /chats/{chat}/step` |

- One link carries one device's messages in order, one writer each, so a reply's last words can't
  arrive after the reply itself, nor an older state after a newer one. A device takes a chat's
  entries only up to the last that the message it handles told of.
- A device that falls 256 messages behind loses its link, and gets everything again once it opens.
- Each side pings the link every 5 s and closes it when 10 s pass without an answer: a device whose
  app was killed or reinstalled leaves a link that looks open, and nobody would open a new one.

What stays HTTP, because it asks and waits for an answer, or carries a lot:

| Route | Why |
|---|---|
| `GET /chats/{chat}/events?since=` | a chat's entries can be large |
| `POST /chats/pull` | a device leaving waits for each other device to copy its chats, or why not |
| `POST /chats/{chat}/messages`, `POST /chats/{chat}/stop`, `DELETE /chats/{chat}/queue/{message}` | the device running the chat answers yes or why not |
| `POST /screen` | a WebRTC offer, answered by the device that shares |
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

### Host and origin

`State.Host` names the phone or computer a device runs on, never by its name, which goes stale on a rename
or a reinstall. It is this install's DeviceID hashed with the network (`hostSeed`), so one device has
unrelated hosts in two networks. Two xenon apps on one device, such as the sideloaded and the store app on
a phone, each tell their network address on the first free loopback port from `hostPort`, find each other
there, and tell the least of their hosts (`agreeHost`). Until each has told its state, the host is "".

Every call says whom it acts for, in the `Xenon-Origin` header: the agent's host, and whether it is a store
build's (`State.Store`). A device that calls another for a third passes the third's origin on, so a chain
of calls still counts as its first device's. `MayAct(ctx, target)` keeps two rules, refusing when it can't
tell:

- A store build's agent never acts on its own host: on itself, another app of its phone, or through a
  keyboard or a device in between.
- A device acts on itself for its own agent, and for devices on other hosts only.

The full build otherwise acts as before: the person's own devices trust each other.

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
| `Handle(kind, handle)`, `OnLink(opened, closed)` | link.go | what to do with a link's messages, and as links open and close |
| `Send(device, kind, v)`, `SendAll(kind, v)`, `Linked()` | link.go | tell linked devices, in order |
| `Call(ctx, device, method, path, in, out)` | server.go | one JSON call to a device; its no is a `*Refusal` |
| `Caller(r)` | server.go | the device that made a request to Serve |
| `ListenPacket()` | server.go | a UDP port on this device's network address, for screen's WebRTC |
| `Proxy()` | proxy.go | a SOCKS5 proxy on 127.0.0.1, for apps not written in Go |
| `Peers()` | peers.go | the other devices, online or not, each with the State it told (empty while offline) |
| `AskCode()`, `Add()`, `Remove()` | joinservice.go | a code for a device without a browser to show; adding the device showing one; removing another device |

`Config` (`config.go`) comes from `xenon.jsonc` (`controlUrl`, `joinSeconds`, `peerPort`, and
`joinUrl` and `memberUrl`, the join service from outside and inside the network), except
`Hostname`, `Dir`, `Secrets` and the first `State`, which the app sets.

The device's keys are tsnet's state, kept in the app's `Secrets` under `network.state`
(`store.go`), so a reinstalled app joins as the device it was rather than adding a new one: the
Keychain and the desktop's credential store outlive the app, and Android keeps it in Block Store.
`Forget` clears it.
