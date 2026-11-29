# xenon-join

Adds a device without a browser, such as a watch, to a network by a six-digit code. The device asks
for a code from the internet and shows it; a device already in the network sends the code typed on
it, and this service, itself a device of the network, adds the waiting one to that person's network
through Headscale. A code works once and lasts 10 minutes, and guesses are limited. Before adding
it, the service deletes that person's offline devices with its hostname, taken for its old copies,
so it keeps its name rather than becoming "watch-2".

## Set up

1. A Headscale API key, and a pre-auth key tagged `tag:xenon-join` for its first start.
2. In Headscale's policy: `"tagOwners": {"tag:xenon-join": []}` and an ACL letting `autogroup:member`
   reach `tag:xenon-join:8791`.
3. The web server sends `/add-device/` to it (`-listen`, `127.0.0.1:8792` by default), ahead of
   Headscale's own `/`.
4. Run it with `HEADSCALE_URL`, `HEADSCALE_API_KEY` and `TS_AUTHKEY` in its environment.
