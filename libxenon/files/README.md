# files

The `list_files` and `send_files` tools: the model lists a device's files and sends them to another device's xenon folder, a folder the person sees, such as Downloads.

- `list_files` gives the newest 100 files, so a big folder doesn't flood the model. A path with no folder is in the xenon folder. A path outside it needs the person to allow the `files` access first.
- `send_files` sends each file through the other device's tools. One file can be up to 512 MiB. It travels in 2 MiB pieces, so neither device holds a whole file in memory.
- A device keeps at most 16 files still arriving, and 2 GiB of them at once, so senders can't fill its disk. A file whose next piece waits more than an hour is dropped.
- Once the last piece is in, the file takes its own name, or `name (1).ext` and so on if that name is taken.
