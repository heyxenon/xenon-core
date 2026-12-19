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

A device can also delete its whole network, which is the person's account. The service first deletes
the person's user in Zitadel, where they signed in, then each device of the network, the caller last,
then the Headscale user. Each device then hears it was removed. If the Zitadel user can't be deleted,
nothing is, so the person can ask again. The `devices.json` entries of the deleted devices go with them;
codes are kept only in memory, for 10 minutes.

## Set up

1. A Headscale API key, and a pre-auth key tagged `tag:xenon-join` for its first start.
2. In Headscale's policy: `"tagOwners": {"tag:xenon-join": []}` and an ACL letting `autogroup:member`
   reach `tag:xenon-join:8791`.
3. The web server sends `/add-device/` to it (`-listen`, `127.0.0.1:8792` by default), ahead of
   Headscale's own `/`.
4. A Zitadel service user with the Org User Manager role and a personal access token, so deleting a
   network deletes the person's sign-in too.
5. Run it with `HEADSCALE_URL`, `HEADSCALE_API_KEY` and `TS_AUTHKEY` in its environment, and
   `ZITADEL_URL`, Headscale's `oidc.issuer`, and `ZITADEL_TOKEN`, that token. Without them, deleting a
   network whose person signed in with OIDC fails.
