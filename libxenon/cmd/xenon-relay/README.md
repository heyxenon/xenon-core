# xenon-relay

An Apple Watch lets apps make only HTTPS requests, so it can't open the connections xenon needs. The
relay opens them for it. The watch is still a device of its own, with its own keys. Through the relay
it reaches Headscale, the server that runs the private network, and Headscale also passes the
watch's traffic on to your other devices (as a DERP server).

The watch encrypts everything end to end, so the relay only passes bytes on, and only to that one
server. Each stream must start with a TLS hello that names the server: the web server there hosts
other sites too, so any other stream is refused.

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
