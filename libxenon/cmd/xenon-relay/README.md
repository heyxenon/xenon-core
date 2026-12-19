# xenon-relay

Carries the network connections of a device that can't open any itself: an Apple Watch lets apps
make only HTTPS requests. The watch is still a device of its own, with its own keys; it reaches
Headscale, which is the DERP server too, through the relay, and its peers through DERP. The relay
only pipes bytes the watch encrypts end to end, and only to that server: a stream must start with a
TLS hello that names it, as the web server there serves other sites too and trusts its own address.

| Call | Takes | Answers |
|---|---|---|
| `POST /relay/streams` | `{"target":"heyxenon.store:443"}` | `{"id","remote"}` |
| `POST /relay/streams/{id}` | bytes to send, 64 KB at most | 204; 403 if the hello names another server |
| `GET /relay/streams/{id}?wait=25` | | the bytes received, or none after `wait` seconds; 410 once closed and read |
| `DELETE /relay/streams/{id}` | | 204 |

Each address can open 8 streams at once and 30 a minute; a stream closes after a minute unused or
once it carried 256 MB either way.

## Set up

The web server sends `/relay/` to it as it is (`-listen`, `127.0.0.1:8794` by default, with a timeout
longer than the 25 s poll), ahead of Headscale's own `/`; `-control` names Headscale.

## Container

```sh
docker run -p 127.0.0.1:8794:8794 ghcr.io/heyxenon/xenon-relay -control https://your-headscale.example
```

The image listens on `0.0.0.0:8794`; publish the port only to the web server in front.
