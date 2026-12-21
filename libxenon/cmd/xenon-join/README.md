# xenon-join

Adds a device without a browser, such as a watch, to a network by a code it shows: eight digits, or six for older apps.

**How it works.** The device asks for a code from the internet and shows it. You type it on a device
already in your network, and this service, itself a device of the network, adds the waiting one to
your network through Headscale, the server that runs the private network. A code works once and
lasts 10 minutes. Wrong codes are limited to 10 an hour per network and 30 a minute across all
networks, so guessing from many accounts doesn't help.

**Rejoining.** With its code request, a device sends a random ID it keeps across reinstalls, and the
service keeps each node's ID in `devices.json` in `-dir`. When that device joins again, the service
first deletes its old offline copy, so it keeps its name rather than becoming "watch-2". It never
deletes another device, even one with the same name.

A device in the network can also remove another device of its network, such as a lost phone. The
service looks the caller up with WhoIs, so it only touches the caller's own network, and it never
removes the caller itself, which leaves the network instead.

A device can also delete its whole network, which is the person's account. The service first deletes
the person's user in Zitadel, where they signed in, then each device of the network, the caller last,
then the Headscale user. Each device then hears it was removed. If the Zitadel user can't be deleted,
nothing is, so the person can ask again. Without `ZITADEL_URL` and `ZITADEL_TOKEN` it deletes nothing
and says so. The `devices.json` entries of the deleted devices go with them; codes are kept only in
memory, for 10 minutes.

A device can also send an answer its person reported as wrong, with their note, which the person sends
from the app. Each is one line in `reports.jsonl` in `-dir`, readable only by the service: the time, the
network's user ID, the answer and the note, nothing else of the chat. Reports go after 30 days, checked
at start and daily, and with their account. A burst of 20, then one every 5 minutes, per network.

## Set up

1. A Headscale API key, and a pre-auth key tagged `tag:xenon-join` for its first start.
2. In Headscale's policy: `"tagOwners": {"tag:xenon-join": []}` and an ACL letting `autogroup:member`
   reach `tag:xenon-join:8791`.
3. The web server sends `/add-device/` to it (`-listen`, `127.0.0.1:8792` by default), ahead of
   Headscale's own `/`.
4. A Zitadel service user with the Org User Manager role and a personal access token, so deleting a
   network deletes the person's sign-in too.
5. Run it with `HEADSCALE_URL`, `HEADSCALE_API_KEY` and `TS_AUTHKEY` in its environment, and
   `ZITADEL_URL`, Headscale's `oidc.issuer`, and `ZITADEL_TOKEN`, that token. Without them, no
   account can be deleted.

## Container

```sh
docker run -p 127.0.0.1:8792:8792 -v xenon-join:/var/lib/xenon-join \
  -e HEADSCALE_URL -e HEADSCALE_API_KEY -e TS_AUTHKEY -e ZITADEL_URL -e ZITADEL_TOKEN \
  ghcr.io/heyxenon/xenon-join -control https://your-headscale.example -listen 0.0.0.0:8792
```

The volume keeps the node's keys, `devices.json` and `reports.jsonl`. Publish the port only to the
web server in front. `TS_AUTHKEY` is needed on the first start only.
