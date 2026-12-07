# Chats, for the apps

Chats belong to the network. Every device keeps a copy of every chat, and any
device can send to any chat. A turn of a chat runs on one device at a time,
the holder of the chat's lease, which every device hears of over its links.
A message goes to the holder:
- **The chat's turn is running, or messages wait for it:** the message waits
  on the holder, for its next turn.
- **The chat is idle:** the holder hands the chat to the device the message
  was sent from, or the device that one thinks on (see Who answers).
- **The holder can't be reached, and the link to it is down:** the sender
  takes the chat over. When the holder can't be reached but its link is up,
  it is only slow, and `send` fails with `chat.couldnt_reach`.
- **The holder is an iPhone whose xenon iOS paused:** its Bluetooth keyboard
  wakes it first (`Config.Wake`, see control's README).

A chat no device has held yet counts as held by the device that wrote its
first event, which every copy agrees on, so only one device takes its lease
on. A device handed a chat holds it while it catches up with the other's
copy, queueing what comes meanwhile; should it fail to catch up, it hands
the chat back with the messages waiting for it, and doesn't take the chat on
again until it has caught up. Before each turn starts, a device catches its
copy up with each peer it is linked to, and runs the turn only if the lease
is still its own.

Each change of holder counts up the lease's epoch. A device that hears of a
newer lease naming another device stops the turn it runs of that chat (its
open tool calls are answered as interrupted), and hands the chat's messages
still waiting on it to the new holder. No timer decides anything: an iPhone
frozen mid-turn learns it lost the chat only once its link opens again.

A device that joins catches up with the others before it answers anything,
and drops from its queue every message another device's turn answered, so
no message is answered twice while the devices can reach each other.

**During a network cut** two devices may each take a chat over and both
answer it, even the same message. Once they meet, the chat holds both turns,
in the order they started, and nothing is lost or split; but tools may have
acted twice. Only a server could prevent it, and the chats have none.

The apps reach this through `bind`. Each call is `Call(name, args)`: it
takes JSON and answers JSON, or an error. Events come to `Host.Event(topic,
body)`, with a JSON body, on a background thread. Times are RFC 3339 strings.
Fields marked `?` are left out when empty.

What Go says to the person comes as a `Word` from `common/words/en.json`, so
each app says it in the person's language: e.g.
`{"word":"chat.offline","args":{"device":"mac"}}`, where `args` fills the
word's holes by name. A call's error, and a turn's `error`, is a `Word` as
JSON, or else plain text from outside xenon, such as a model service's own
message: show that as it is, under a line of the app's own. The words file
comes with the apps' design PR.

## Calls

| Call | Takes | Answers |
|---|---|---|
| `chats` | `{}` | `[Chat]`, the one updated last first |
| `history` | `{"chat"}` | `[Entry]`, oldest first; `[]` for a chat this device doesn't hold yet |
| `queue` | `{"chat"}` | `[Queued]`: what waits for the chat's next turn, on any device, oldest first |
| `send` | `{"chat","text","message"?}` | `{"chat","message"}`; with `"chat":""` it starts a chat |
| `stop` | `{"chat"}` | `{}`; stops the chat's turn, on whichever device it runs; the queue stays |
| `unqueue` | `{"chat","message"}` | `{}`; takes a waiting message off the queue, on whichever device it waits |
| `rename` | `{"chat","title"}` | `{}` |
| `delete` | `{"chat"}` | `{}`; deletes the chat on every device |
| `leave` | `{"anyway"?}` | `{}`; see Leaving |
| `models` | `{}` | `[Provider]`: the providers and models a device can answer with |
| `model` | `Who` | `{}`; see Who answers |
| `sources` | `{}` | `[Source]`: the model this device answers with, if any, for the Model page |

`message` is the message's ID. The apps make one, a UUID, for each chat's
draft, and a new one whenever its text changes: sending the same text to
the same chat again after a failed send then never gets it answered twice,
and an edited message is answered as written. Without one, Go makes one.

`send` can take up to a minute while it reaches the device that runs the
chat, so call it off the UI thread. Two of its errors need more than
showing: `chat.offline`, when the device the message must go to can't be
reached (see Who answers), and why this device's model can't answer when
the message needs it: `model.nothing_answers` when none is chosen, so offer
to choose who answers, or the model's own word, such as `model.key_missing`.

A new chat shows up in `chats` and `history` once its first turn has stored
its first message. Until then, show it from `send`'s answer and the `queue`
event.

`unqueue` fails once the message's turn has started.

## Shapes

```
Who      {"provider"?, "name"?, "key"?, "thinkOn"?}
Provider {"id", "name", "models":[{"id", "name", …}], …}
Source   {"id", "kind", "provider", "name", "model", "state", "why"?, "inUse"}
Chat     {"id", "title", "updated", "turn"?}
Entry    {"id", "author", "at", "device", "parts", "stopped"?}
Queued   {"id", "chat", "text", "from", "arrived"}
Turn     {"chat", "device", "state", "error"?}
Word     {"word", "args"?}
```

- **`Provider`**: catwalk's provider, as `models` lists it. `Who.provider`
  is its `id`, and `Who.name` the `id` of one of its models.
- **`Source`**: `kind` is `"cloud"`; `name` is the model's name to show and
  `model` its ID. `state` is `"ready"`, or `"failed"` with `why`, a `Word`
  as JSON, when the model can't be used.
- **`Chat.title`**: the start of its first message until someone renames it.
  It may be `""` for a moment while a chat starts.
- **`Chat.turn`**: the chat's last turn this device knows of since it
  opened: one running on any device, else this device's last, else another
  device's. Use it for a screen that opens mid-turn.
- **`Entry`**: one step of the chat.
  - `author` is `"user"` or `"xenon"`.
  - `device` is the device that stored it, or `""` if that device hadn't
    joined the network yet.
  - `parts` are genai parts:
    - `{"text"}`: what was said or written;
    - `{"text","thought":true}`: xenon's thinking;
    - `{"functionCall":{"name","args"}}`: a tool call.
  - A user entry has one text part per message, because messages that waited
    together are answered together.
  - `stopped` is true on xenon's entry that holds what a reply had written
    when its turn was stopped: text only, no thoughts. Show it as a reply
    marked as stopped.
- **`Queued`**: a message waiting for its chat's next turn.
  - `id` is the message's ID, as `send` answered.
  - `from` is the device it was sent from.
  - `arrived` is when it reached the device that will answer it.
- **`Turn`**: a turn, which runs on `device`. `device` is `""` for a turn on
  this device before it joined the network. See Turn states.

## Events

| Topic | Body | When |
|---|---|---|
| `chats` | `[Chat]`, the whole list | A chat starts, arrives from another device, is renamed or deleted, or a turn ends |
| `history` | `{"chat","entries":[Entry],"whole"?}` | Entries join a chat's history, here or copied from another device. With `"whole":true`, `entries` is the whole history: replace what is shown |
| `step` | `{"chat","parts"}` | A piece of a reply's text or thoughts as the model writes it, on this device or another |
| `turn` | `Turn` | A turn starts or ends |
| `queue` | `{"chat","queue":[Queued]}` | What waits for the chat's next turn changes, on any device |
| `status` | `Word`, or `{}` | What to say about who answers changes; see Who answers |
| `sources` | `[Source]` | `model` changes who answers |

- **Steps show a reply as it is written.** A step's parts are `{"text"}`
  and `{"text","thought":true}` only, and each adds to the text before it.
  Tool calls never come as steps. One rule for an app:
  - Append each step to a live reply, text to text and thoughts to
    thoughts.
  - When a `history` event brings an entry from xenon, clear the live reply:
    the entry holds all of it, tool calls too. Clear it too when the turn
    ends.

  On every device, a reply's entry comes after its last step, and no step
  comes after its turn ended.
- **Turn events can skip.** Another device's quick turn may arrive as `done`
  with no `running` before it.
- **`whole:true` comes when a turn from another device sorts in before
  what was shown,** as when two devices answered a chat while a network cut
  kept them apart. A chat never splits or loses an entry: see Keeping the
  copies alike.
- **`queue` lists each message once**, on whichever device it waits.

## Keeping the copies alike

A chat is the set of events every device wrote to it, each with an ID made
once, by ADK or from what it answers. Copies merge by union, so two copies
that each gained events while apart both end up with all of them, and none
is ever rewritten or deleted but with the whole chat.

- **Order.** Entries come turn by turn: each turn's together, in the order
  they were written, and the turns by when each started. It hangs on the
  events alone, so every device shows the same order.
- **What a copy holds** is told as, for each device that wrote to the
  chat, the time of its latest event, how many there are, and a digest of
  their IDs. A device that lacks some asks for that device's events after
  its own latest, or for all of them when the digests still differ: a copy
  that lost events, as to a damaged database, gets them back from a peer,
  and two copies with as many events but not the same ones both end with
  all of them.
- **Pictures** that tools returned are kept by their hash, and a device that
  copies in a chat fetches the newest ones it may still show.
- **A device on an older xenon** syncs chats the old way, so its copies are
  left alone and a message it forwards is refused with `chat.update_xenon`;
  sending to a chat it runs fails with `chat.peer_outdated`.
- **A chat deleted** on any device stays deleted everywhere, and a turn of
  it running elsewhere stops. **A title** is the one given last.

## Turn states

`turn.state` is one of:

| State | Meaning |
|---|---|
| `running` | The turn is answering. |
| `done` | It answered. |
| `stopped` | Someone stopped it, its device lost it while away, or the app closed while it ran a tool: such a turn isn't run again by itself, and the model learns the tool was interrupted with the next message. What it stored stays, and the reply it was writing, if any, comes first as an entry with `"stopped":true` (with `error` set if that couldn't be kept); when the chat's last entry is that one, it already says the turn stopped. |
| `failed` | It ended with `error`. When the model refused or failed, its messages stay in the history, and the next message's turn answers them too. When there was no model, they stay in the queue. |
| `away` | The device running it went off the network. When it comes back, the next state is how that turn is, or `stopped` if the device lost it. Meanwhile another device may take the chat on. |

## Who answers

Each device answers chats with a model of its own, or thinks on another
device: then the chats it would answer itself go to that device, which
answers them with its model. A device that thinks on another needs no model
of its own.

`model` takes `Who`, who answers from now on, and the app passes the same
`Who` to `New` as `"model"` the next time it starts:
- `{"provider","name","key"}`: this device's own model, from `models`;
- `{"thinkOn":"mac"}`: the device named `mac` answers. Send the device's
  own model with it too, if it keeps one: `model` replaces the whole `Who`;
- `{}`: nothing answers yet.

It takes effect at once, with no restart: a turn already running ends with
the model it began with, and messages that waited for a model are answered:
a device with no model of its own hands them to the device it thinks on.
When the model can't be used, e.g. its key is missing, `model` fails and who
answered before still does.

Each device's state, in the `state` and `peers` events, has `model`: the ID
of the model it answers with, as `models` lists it, or `""` when it has
none. Only a device whose `model` isn't `""` can be thought on.

The `status` event says what to show about who answers, for the empty chat,
the composer, the ask panel and the tray alike: `model.nothing_answers`
when nothing answers, `chat.offline` while the device this one thinks on is
offline, `chat.nothing_answers_on` while it has no model, and `{}` when all
is well. It comes as `Start` begins, and on every change.

While this device thinks on another:
- A new chat, or an idle chat this device ran last, goes to that device,
  which runs it from then on. Its turns still use this device's tools
  through `use_device`.
- A chat another device runs still goes to the device that runs it.
- When the device it must go to can't be reached and its link is down,
  `send` fails with `chat.offline`, and no other model answers instead.
  Offer to wait for it, to think on another device, or to choose who
  answers.
- Thinking on doesn't chain: the device thought on answers with its own
  model, or refuses the message with `chat.nothing_answers_on` when it has
  none.

## Leaving

`leave` takes the device off the network for good, and the device keeps
none of the chats. Before it goes, every other device online copies what
this one has. Unless `{"anyway":true}` is passed, `leave` fails, and the
device goes on as before:
- while a turn runs here or messages wait here;
- when no other device is online to keep the chats;
- when a device online couldn't copy them, e.g. because it is answering one
  of them.

It also fails, with `anyway` too, when the device can't sign out of the
network: `leave.couldnt_sign_out`. Once it has signed out, the app hears
`removed` and joins again, as when another device removes it.

With `anyway`, a turn running here stops, messages waiting here are lost,
and so is anything no device online copied. When the app's `peers` list is
empty, this is the only device, and leaving deletes the chats for good:
warn the person before sending `anyway`.
