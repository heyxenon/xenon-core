# network

This device on the xenon network: a Tailscale node inside the app (tsnet), joined to xenon's own
server (Headscale). Every device of one person is on one network; nothing else can reach them.
The network client sends no logs to Tailscale.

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
│  └─ the other packages' Routes ─────────────► /press/ /unlink/ /ring/ /bell/ /screen /chats /plugins /mcp /model
├─ OnRemoved: the server stops accepting it ──► Forget the keys ──► "removed" ──► the app joins again
├─ Remove(device): cmd/xenon-join deletes another device of this network, which then hears "removed"
├─ DeleteNetwork: cmd/xenon-join deletes every device of it and the person's account; each hears "removed"
├─ SendReport: cmd/xenon-join keeps an answer the person reported, with their note
└─ Close (keys kept) · SignOut (the server drops the keys) · Forget (keys gone)
```

## State

`State` (`schema.go`) is what a device tells the others about itself: label, kind, platform, and
each feature's fields (control, buddy, model, and `lends`: the model it lends, how it is, and
whether a borrowed call runs on it). A feature that has more to tell adds a field there.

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
the link closes ──► forget its state and what it runs ──► the device whose name sorts first
                     dials again while tsnet says the other is online
```

| Message | Sent when |
|---|---|
| `{"kind":"state","body":State}` | the link opens, and whenever this device's state changes |
| `{"kind":"chats","body":[Summary]}` | the link opens |
| `{"kind":"chat","body":{"summary","status"}}` | a chat changes |
| `{"kind":"step","body":{"chat","parts"}}` | a reply is being written |
| `plugins`, `voice_*` | plugins change, or someone talks through another device (see plugins and voice/talkto) |

- One link carries one device's messages in order, one writer each, so a reply's last words can't
  arrive after the reply itself, nor an older state after a newer one. When a message says a
  chat changed, the device fetches entries only up to the one that message names, so it never
  reads ahead of what it was told.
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
| `POST /screen/stopped` | the sharer tells a watcher why it ended the share |
| `GET /press/{target}` | its own WebSocket, to a device or through its buddy |
| `POST /unlink/{target}`, `POST /ring/{target}`, `GET /bell/{target}` | another keyboard takes a device over, so this one lets go; a device asks this one to ring its doorbell; a device fetches the secret this doorbell keeps for it |
| `/plugins/...` | listing, running, switching and removing another device's plugins |
| `/mcp` | the model's tools, in MCP's own protocol |
| `POST /model/v1/chat/completions`, `GET /model/v1/models` | another device's turn calls the model this device lends, streamed |

### Removing a device

`Remove(device)` asks the join service inside the network to take another device off, such as a
lost phone; only the server can. That device's keys stop working, `OnRemoved` fires on it, and it
forgets them and hears "removed". A device can't remove itself; it leaves the network instead.

`DeviceID` is a random ID kept in the app's secrets, so it outlives a reinstall. A device that
joins by code sends it with `AskCode`, and the join service first deletes that device's old
offline copy, so a reinstalled watch keeps its name instead of becoming "watch-2".

### Host and origin

`State.Host` names the phone or computer a device runs on, never by its name, which goes stale on a rename
or a reinstall. It is this install's DeviceID hashed with the network (`hostSeed`), so one device has
unrelated hosts in two networks. Two xenon apps on one device, such as the sideloaded and the store app on
a phone, each tell their network address on the first free loopback port from `hostPort`, find each other
there, and tell the least of their hosts (`agreeHost`). Until each has told its state, the host is "".

Every call says whom it acts for, in the `Xenon-Origin` header: the agent's device and its host. A device
that calls another for a third passes the third's origin on, so a chain of calls still counts as its first
device's. `Serve` turns away every call from another xenon app of this device, or made for one, but the
link: one found on the loopback, or one that tells this host. So an app beside it, such as a store build,
can't use this one's tools, screen, chats or plugins. The loopback only finds xenon apps, by the address
they tell there, and is used for nothing else. A host not known yet, as at the start or from an older
version or the watch, counts as another device's, so a call from another device is never refused for it.

### Why links

- Pushes go over one WebSocket, so a device hears a change at once and in order.
- Calls that wait for an answer stay HTTP, since each needs its own answer and timeout, and a big
  chat history would otherwise hold up everything behind it.
- A WebSocket rather than server-sent events, which go one way, so two devices would need two
  streams; presses already use a WebSocket, with `github.com/coder/websocket`.

## For the features

| Name | File | What it does |
|---|---|---|
| `URL(device, path)` | server.go | `http://phone:8790/path`, a device's peer server |
| `HTTPClient()` | server.go | calls the other devices through the network |
| `Handle(kind, handle)`, `OnLink(opened, closed)` | link.go | what to do with a link's messages, and as links open and close |
| `Send(device, kind, v)`, `SendAll(kind, v)`, `Linked()` | link.go | tell linked devices, in order |
| `Call(ctx, device, method, path, in, out)` | server.go | one JSON call to a device; its no is a `*Refusal` |
| `Caller(r)` | server.go | the device that made a request to Serve |
| `ListenPacket()` | server.go | a UDP port on this device's network address, for screen's WebRTC |
| `Peers()` | peers.go | the other devices, online or not, each with the State it told (empty while offline) |
| `AskCode()`, `Add()`, `Remove()` | joinservice.go | a code for a device without a browser to show; adding the device showing one; removing another device |

`Config` (`config.go`) comes from `xenon.jsonc` (`controlUrl`, `joinSeconds`, `peerPort`, and
`joinUrl` and `memberUrl`, the join service from outside and inside the network), except
`Hostname`, `Dir`, `Secrets` and the first `State`, which the app sets.

The device's keys are tsnet's state, kept in the app's `Secrets` under `network.state`
(`store.go`), so a reinstalled app joins as the device it was rather than adding a new one: the
Keychain and the desktop's credential store outlive the app, and Android keeps it in Block Store.
`Forget` clears it.
