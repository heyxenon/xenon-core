# xenon-join

Adds a device without a browser, such as a watch, to a network by a six-digit code. The device asks
for a code from the internet and shows it; a device already in the network sends the code typed on
it, and this service, itself a device of the network, adds the waiting one to that person's network
through Headscale. A code works once and lasts 10 minutes, and guesses are limited. A device sends a
random ID it keeps across reinstalls with its code request, and the service keeps each node's ID in
`devices.json` in `-dir`. When that device joins again, the service first deletes its old offline
copy, so it keeps its name rather than becoming "watch-2"; another device is never deleted, even one
with the same name.

A device in the network can also remove another device of its network, such as a lost phone. The
service looks the caller up with WhoIs, so it only touches the caller's own network, and it never
removes the caller itself, which leaves the network instead.

## Set up

1. A Headscale API key, and a pre-auth key tagged `tag:xenon-join` for its first start.
2. In Headscale's policy: `"tagOwners": {"tag:xenon-join": []}` and an ACL letting `autogroup:member`
   reach `tag:xenon-join:8791`.
3. The web server sends `/add-device/` to it (`-listen`, `127.0.0.1:8792` by default), ahead of
   Headscale's own `/`.
4. Run it with `HEADSCALE_URL`, `HEADSCALE_API_KEY` and `TS_AUTHKEY` in its environment.

## Container

```sh
docker run -p 127.0.0.1:8792:8792 -v xenon-join:/var/lib/xenon-join \
  -e HEADSCALE_URL -e HEADSCALE_API_KEY -e TS_AUTHKEY \
  ghcr.io/heyxenon/xenon-join -control https://your-headscale.example
```

The volume keeps the node's keys and `devices.json`. The image listens on `0.0.0.0:8792`; publish the port only to the web server in front. `TS_AUTHKEY` is needed on the first start only.
