# usage

Usage counts, sent with a random usage ID and no account. It is **off** until the person turns on "Share usage counts" (calls `usage` and `usage.share`). A store build (`-tags store`) sends nothing, whatever the setting or secret, and `usage` answers `"offered":false` so its app hides the switch. While it is off, nothing new is sent and no event is built; a count already on its way when it is turned off may still arrive.

## What is sent

Each event goes straight to Google Analytics (the address in `xenon.jsonc`, `usage`). Google Analytics receives your IP address and a rough location. Each event carries:

- a random id made each time sharing turns on and dropped when it turns off, which ties counts together and is not linked to a person, account or device name;
- the app's platform (such as `android`), device kind (such as `phone`), app version and language tag (such as `en-IN`), and the country in that tag;
- the event's name and its counts.

| Event | When | Counts |
|---|---|---|
| `first_opened` | the first start with sharing on | how the app was installed (`store`, `sideload` or `direct`) |
| `update_installed` | a start with a newer version | |
| `opened` | each start | |
| `device_joined` | a device joins the network | its kind and platform, and the network counts below |
| `device_left` | a device leaves | the network counts below |
| `network_snapshot` | once a day | the network counts, and the platform of the device that thinks |
| `thinker_chosen` | the person picks where the model runs | `here`, `other` (another device answers) or `borrowed` (another device's model) |
| `service_connected` | a sign-in works | the service, such as `chatgpt` |

The network counts are numbers: devices, phones, computers, TVs and watches.

## What is never sent

Chat text, file names, device names, labels, addresses, keys, accounts or e-mail addresses.

## Where it is kept

`usage.json`, beside the network folder, holds the id (while sharing is on), the choice, the last version and the last snapshot day. The API secret is put in at build time (`USAGE_SECRET` for `build.sh`); a build without it never sends.

```sh
go test ./internal/usage/ ./bind/
```
