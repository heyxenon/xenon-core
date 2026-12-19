# cmd

- `xenon-stdio`: runs `bind` as a process of its own for the Linux app, which talks to it with one JSON object per line. The comment in `main.go` says why the Linux app can't load the library.
- `xenon-c`: builds `bind` as a C library for the Windows app.
- [`xenon-join`](xenon-join/README.md): the server that adds browserless devices by a code and removes devices.
- [`xenon-relay`](xenon-relay/README.md): the server that carries an Apple Watch's connections.

`../build.sh desktop` builds `xenon-stdio` on Linux and `xenon-c` on Windows. The two servers are plain Go programs: `go build ./cmd/xenon-join`. Each has a container image too (`ghcr.io/heyxenon/xenon-relay`, `ghcr.io/heyxenon/xenon-join`); see its README.

On Windows and Linux, keys and sign-in tokens are kept in the system keyring. A keyring call that doesn't finish in 30 seconds, such as one waiting for a keyring nobody unlocks, fails with `app.keyring_locked`, or with `app.keyring_missing` when the keyring service has no login or default keyring. On Linux with no keyring service, they go to `secrets.json` in the app's folder, readable only by you, and stay there even if a keyring service appears later, so none are lost.
