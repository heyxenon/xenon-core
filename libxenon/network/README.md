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
└─ Close (keys kept) · SignOut (the server drops the keys) · Forget (keys gone)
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

## For the features

| Name | File | What it does |
|---|---|---|
| `URL(device, path)` | server.go | `http://s26:8790/path`, a device's peer server |
| `HTTPClient()` | server.go | calls the other devices through the network |
| `Call(ctx, device, method, path, in, out)` | server.go | one JSON call to a device; its no is a `*Refusal` |
| `Caller(r)` | server.go | the device that made a request to Serve |
| `ListenPacket()` | server.go | a UDP port on this device's network address, for screen's WebRTC |
| `Proxy()` | proxy.go | a SOCKS5 proxy on 127.0.0.1, for apps not written in Go |
| `Peers()` | peers.go | the other devices, online or not, each with the State it told (empty while offline) |

`Config` (`config.go`) comes from `xenon.json` (`controlUrl`, `joinSeconds`, `peerPort`), except
`Hostname`, `Dir` and the first `State`, which the app sets.
