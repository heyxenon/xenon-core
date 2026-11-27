# xenon-devices

Runs next to Headscale and removes a device from a network when another device of that network asks
(`POST /remove {"device"}`). It joins as a device itself, so it knows who is asking and needs no
login. It only touches the caller's own network, and never the caller.

## Set up

1. Create a Headscale API key, and a pre-auth key tagged `tag:xenon-devices`:

   ```sh
   headscale apikeys create --expiration 365d
   headscale preauthkeys create --tags tag:xenon-devices --expiration 1h
   ```

2. Let every device reach it on port 8791, in Headscale's policy:

   ```json
   "tagOwners": {"tag:xenon-devices": []},
   "acls": [{"action": "accept", "src": ["autogroup:member"], "dst": ["tag:xenon-devices:8791"]}]
   ```

3. Build it with `go build ./cmd/xenon-devices` and run it as a service, with the keys in its
   environment:

   ```sh
   HEADSCALE_URL=http://127.0.0.1:8080 HEADSCALE_API_KEY=… TS_AUTHKEY=… xenon-devices -dir /var/lib/xenon-devices
   ```
