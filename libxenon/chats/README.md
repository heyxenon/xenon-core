# Chats, for the apps

Chats belong to the network. Every device keeps a copy of every chat, and any
device can send to any chat. A turn of a chat runs on one device at a time:
- **The chat's turn is running, or messages wait for it:** the message waits
  on that device, for that device's next turn.
- **The chat is idle:** the device the message was sent from runs it, or
  the device that one thinks on (see Who answers).
- **The running device can't be reached within 10 seconds:** the sender
  takes the chat on.
- **The device is an iPhone, and iOS has paused xenon there:** a doorbell
  on a nearby device wakes it first, and its Bluetooth keyboard, if it has
  one, brings xenon to the front (`Config.Wake`, see control's README).

Each device keeps its chats in `chats.db`. When it opens, xenon checks the
file and repairs a broken index, keeping the newest copy of a row that the
damage let in twice. A full disk shows as `common.no_space`.

A device that joins catches up with the others before it answers anything,
so a message still queued on it that another device answered meanwhile isn't
answered twice.

The apps reach this through `bind`. Each call is `Call(name, args)`: it
takes JSON and answers JSON, or an error. Events come to `Host.Event(topic,
body)`, with a JSON body, on a background thread. Times are RFC 3339 strings.
Fields marked `?` are left out when empty.

What Go says to the person comes as a `Word` from `common/words/en.json`, so
each app says it in the person's language: e.g.
`{"word":"chat.offline","args":{"device":"mac"}}`, where `args` fills the
word's holes by name. A call's error, and a turn's `error`, is a `Word` as
JSON, or else plain text from outside xenon, such as a model service's own
message: show that as it is, under a line of the app's own.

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
| `sources` | `{}` | `[Source]`: every way this device can answer (accounts signed in, providers with a saved key, your own servers, models your other devices lend (from the next release), and the model in use), for the Model page |

`message` is the message's ID. An app that makes its own, e.g. a UUID, and
sends again with the same one after an error, doesn't get it answered
twice, even for a new chat: a new chat is named after its first message.
Without one, Go makes one.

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
Source   {"id", "kind", "provider", "name", "email"?, "device"?, "model", "state", "why"?, "inUse", "downloaded"?, "notDownloaded"?}
Chat     {"id", "title", "updated", "turn"?}
Entry    {"id", "author", "at", "device", "parts", "stopped"?}
Queued   {"id", "chat", "text", "from", "arrived"}
Turn     {"chat", "device", "state", "error"?}
Word     {"word", "args"?}
```

- **`Provider`**: catwalk's provider, as `models` lists it. `Who.provider`
  is its `id`, and `Who.name` the `id` of one of its models.
- **`Source`**: `kind` is `"account"`, `"cloud"`, `"endpoint"` (your own
  server), `"local"` (a model on this device) or `"device"` (a model another
  device lends, named by its label in `device`). `name` is what the page
  shows, and `model` the model's ID. `state` is `"ready"`, or `"failed"`
  with `why`, a `Word` as JSON, when the model can't be used; a local or lent
  model can also be `"starting"` or `"stopped"`, and a lent one `"busy"` or,
  only while in use, `"offline"` or `"notlent"`. While a local model starts,
  `downloaded` is the percent of it downloaded. `notDownloaded` marks the
  model in use when it isn't downloaded yet.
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
- **`whole:true` comes after a fork.** Two devices that wrote a chat while
  out of reach of each other settle it the same way. The chat keeps the way
  that came first. The other way becomes a new chat titled `"<title>
  (<device>)"`, or `"<title> (copy)"` when the device isn't known, which
  arrives in `chats`.
- **`queue` lists each message once**, on whichever device it waits.

## Turn states

`turn.state` is one of:

| State | Meaning |
|---|---|
| `running` | The turn is answering. |
| `done` | It answered. |
| `stopped` | Someone stopped it, or its device lost it while away. What it stored stays, and the reply it was writing, if any, comes first as an entry with `"stopped":true` (with `error` set if that couldn't be kept); when the chat's last entry is that one, it already says the turn stopped. |
| `failed` | It ended with `error`. When the model refused or failed, its messages stay in the history, and the next message's turn answers them too. When there was no model, they stay in the queue. |
| `away` | The device running it went off the network. When it comes back, the next state is how that turn is, or `stopped` if the device lost it. Meanwhile another device may take the chat on. |

## Who answers

Each device answers chats with a model of its own, or thinks on another
device: then the chats it would answer itself go to that device, which
answers them with its model. A device that thinks on another needs no model
of its own.

`model` takes `Who`, who answers from now on, and the app passes the same
`Who` to `New` as `"model"` the next time it starts:
- `{"provider","name","key"?}`: this device's own model, from `models`.
  Send `key` only when the person types one; Go keeps it in the app's
  secrets once the model works. An account's model, or a model on this
  device, needs no key;
- `{"provider":"device:mac","name"}`: this device answers, with the model
  `mac` lends (see Using another device's model);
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
when nothing answers, `chat.offline` while the device this one thinks on, or
borrows a model from, is offline, `chat.nothing_answers_on` while it has no
model, `model.stopped_on`, `model.starting_on` or `model.not_lent` while a
borrowed model can't answer, and `{}` when all is well. It comes as `Start` begins, and on every change.

While this device thinks on another:
- A new chat, or an idle chat this device ran last, goes to that device,
  which runs it from then on. Its turns still use this device's tools
  through `use_device`.
- A chat another device runs still goes to the device that runs it.
- When the device it must go to can't be reached within 10 seconds, `send`
  fails with `chat.offline`, and no other model answers instead.
  Offer to wait for it, to think on another device, or to choose who
  answers.
- Thinking on doesn't chain: the device thought on answers with its own
  model, or refuses the message with `chat.nothing_answers_on` when it has
  none.

### Using another device's model

From the next release, a device that runs a model on itself lends it to the
person's other devices, unless the person turns `lending.set` off there. They list it in `sources`
as `kind:"device"`. Choosing one differs from thinking on that device: this
device keeps the turn, its tools and the chat, and sends only the model
calls there. So the Model page says "Your chat and tools stay here" for it,
and "That device answers the whole chat" for thinking on.

- A lender takes one borrowed call at a time; the next waits 20 seconds for
  it, then fails with `model.busy_on`. Its own chats wait for one call at most.
- A lender never starts its model for a borrower: while it is stopped, a
  turn fails with `model.stopped_on`.
- When the reply breaks off, the turn fails with `model.stopped_on` if the
  lender says its model stopped, else with `chat.away`; the next turn fails
  with `chat.offline` while the lender is offline. Nothing answers instead: choose another
  model, or wait for it.
- A plugin set off by a notice doesn't run on a borrowed model, as with
  thinking on.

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
