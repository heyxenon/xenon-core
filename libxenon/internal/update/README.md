# update

Fetches a newer xenon for the apps that install their own updates: Android from outside Google Play, and Linux. Once a day, and when the person presses Check for updates, it reads a signed list of releases, downloads the build for this device, checks its size and SHA-256 against the list, and answers the call `update` with the file. The app installs it its own way.

It waits for a network that costs nothing, or for the device to charge, unless the person asked.

The Mac updates through Sparkle and Windows through Velopack, which do the same with their own lists. iPhone, Apple Watch and the Play build update from their stores.

## The list

`https://heyxenon.com/files/latest.json`, set in `xenon.json` with the public key:

```json
{"body": {"android": {"version": "0.2", "build": 7, "url": "https://heyxenon.com/files/xenon-0.2.apk", "size": 123, "sha256": "…"}},
 "sig": "…"}
```

`sig` is the ed25519 signature of the exact bytes of `body`. A platform is `android`, `linux-amd64-deb`, `linux-arm64-deb`, `linux-amd64-appimage` or `linux-arm64-appimage`. An app only takes a build higher than its own.

## Signing a release

One ed25519 key signs the list and the Mac's Sparkle appcast. Its public half is `update.publicKey` in `xenon.json` and `SUPublicEDKey` in `apple/project.yml`; the private half never goes in the repository. It lives in the release Mac's keychain, where Sparkle's `generate_keys` keeps it. Export it to a file only for the time you sign:

```sh
generate_keys -x ~/xenon-update.key        # from Sparkle's bin folder
go run ./cmd/xenon-sign -key ~/xenon-update.key -version 0.2 -build 7 \
  android=xenon-0.2.apk \
  linux-amd64-deb=xenon_0.2_amd64.deb linux-amd64-appimage=xenon-0.2-x86_64.AppImage \
  > latest.json
rm ~/xenon-update.key
```

Upload the files, then `latest.json` last, to `https://heyxenon.com/files/`.

- Mac: `generate_appcast --ed-key-file ~/xenon-update.key <folder of zipped apps>` writes `appcast.xml`; upload it beside them.
- Windows: `vpk pack` (see `desktop/README.md`) writes the Velopack feed; upload its `Releases` folder to `https://heyxenon.com/files/windows/`.

To replace the key, run `generate_keys` on a fresh keychain and put the new public key in both places. Builds with the old key then stop taking updates, so ship the new key in a release signed by the old one first.

```sh
go test ./internal/update
```
