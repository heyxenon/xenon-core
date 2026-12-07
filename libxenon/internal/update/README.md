# update

Fetches a newer xenon for the apps that install their own updates: Android from outside Google Play, Linux and Windows. Once a day, and when the person presses Check for updates, it reads a signed list of releases, downloads the build for this device, checks its size and SHA-256 against the list, and answers the call `update` with the file and its SHA-256. The app installs it its own way; on Windows, Velopack applies only that checked file.

On a metered network it doesn't look on its own, even while charging; only the person's Check for updates does. One check runs at a time; another answers that xenon is already downloading.

The Mac updates through Sparkle, which checks its own signed appcast with the same key. iPhone, Apple Watch and the Play build update from their stores.

## The list

`https://heyxenon.com/files/latest.json`, set in `xenon.jsonc` with the public key:

```json
{"body": {"android": {"version": "0.2", "build": 7, "url": "https://heyxenon.com/files/xenon-0.2.apk", "size": 123, "sha256": "…"}},
 "sig": "…"}
```

`sig` is the ed25519 signature of the exact bytes of `body`. A platform is `android`, `windows` (Velopack's full package), `linux-x86_64` or `linux-arm64` (the .deb), or `linux-x86_64-appimage` or `linux-arm64-appimage`. An app only takes a build higher than its own; outside Android the build is the release commit's time in minutes, `$(( $(git log -1 --format=%ct) / 60 ))`.

## Signing a release

One ed25519 key signs the list and the Mac's Sparkle appcast. Its public half is `update.publicKey` in `xenon.jsonc` and `SUPublicEDKey` in `apple/project.yml`. The private half stays with whoever releases, outside this repository.

The release tool in xenon's private ops repository, `ops/publish-update <xenon checkout> <website files folder> <platform>…`, hashes the built files in the website's files folder, signs `latest.json` and, for the Mac, writes the signed `appcast.xml`. Upload the files first and `latest.json` and `appcast.xml` last.

To replace the key, put the new public key in both places and ship that in a release signed with the old key; builds that only know the old key take nothing signed with the new one.

```sh
go test ./internal/update
```
