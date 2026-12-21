# thinking

`thinking` sends each chat turn to a model and runs the tools the model picks, through Google's
ADK. The model can be an AI provider with an API key, a sign-in plan, your own server, or a model on
this device or, from the next release, on another of your devices. The first two parts cover what every turn does and how cloud models and your own servers
are called. The rest follows a model on this device from the moment it is chosen to the moment xenon
stops. Code is named by symbol, so it stays true as lines move. The prompts are `persona.md` and,
for small local models, `persona-small.md`.

Paths: this folder's files are bare (`agent.go`), then `local/…`, `bind/…` and `chats/…` (all under
`libxenon`).

## The packages

```
app            Android, iPhone, Mac, Linux, Windows
 |  ^          Call(name, json)            Host.Event(topic, json)
 v  |
bind           whoAnswers, setWhoAnswers, startWith, use       bind/model.go
               localModel: chooseLocal, startLocal, load,     bind/local.go
               watch, stopLocal, serveOnApp, modelEnded
 |
 v
chats          the queue; each turn asks ownAgent() for the agent, or why there is none
 |
 v
thinking       New (a cloud model), Local (a model on this device) -> Agent: Answer, Warm, Request  ->  ADK
 |
 |  local models only
 v
thinking/local         Download, Start -> Server
 |
 v
thinking/local/device  Chips, Fit, Threads
 |
 v
llama-server   a child process; on iPhone the app runs it. Reached through <dir>/llama.sock
```

| File | Job |
|---|---|
| `agent.go` | `Agent`: one model's llmagent and runner over the chats store; `Answer` runs a turn; `Warm` reads the prompt in ahead |
| `local.go` | `Local`: an `Agent` for the model a `local.Server` runs, its reply capped, with `persona-small.md`; `gone` turns a broken connection into `chat.model_gone`. `Borrowed`: the same for a model another device lends |
| `lend/` | `Lender`: the peer route that passes another device's model calls to llama-server, one at a time; `Client`: the borrower's way there through the network, and the words for how it fails |
| `request.go` | `Request`: the exact body a turn would send the model on this device, from a dry run on a copy of the chat kept in memory; `capture`, in `Local`'s client, keeps it instead of sending it. Voice drafts the reply with it (`voice/README.md#answering-early`) |
| `model.go` | `Models`: catwalk's providers that take a key; `find`, `modelFor` |
| `config.go` | `Config` (xenon.jsonc's `thinking`, with `localModels`, plus per-device fields), `toolsFor`, `Model` |
| `pictures.go` | keeps the images tool results carry and adds them to the next model call |
| `account_model.go` | `Account`: a provider's models called with the person's sign-in instead of a key |
| `endpoint.go` | `Endpoint`: a server of the person's own that speaks the OpenAI or Anthropic API, and the models it lists |
| `retry.go` | `retried`: a model call made again when the network or the provider fails in passing |
| `transport.go` | `bounded`: the wait for a reply's headers, and `stallGuard`, which ends a reply that goes quiet |

## What a turn does

- **Tools by window.** A model whose context window is at most `essentialWindow` gets only the
  essential tools, one up to `standardWindow` also the standard ones, and a larger one every tool
  (`toolsFor`). A small model also asks `use_device` for short lists of another device's tools.
- **Guard.** `Config.Guard` checks every tool call against the chat's latest message, and may refuse
  it or answer in the tool's place, for example for a call a plugin started.
- **The time and the device.** Each turn starts with a `<context>` note: the person's local time,
  and the device they write on when it isn't this one. It goes on the turn, not the system prompt,
  so the prompt stays cacheable.
- **Resends.** `Answer` stores only the messages the chat doesn't hold yet, by their ID. A message
  sent twice is stored once, and a chat that is already answered returns at once.
- **Stop.** When the person stops a turn (`ErrStopped`), the text written so far is kept as a
  stopped reply.
- **Compaction.** Every request resends the whole chat, so a chat is compacted once it reaches
  `compactTokens`, or `compactAt` of the model's window if that comes sooner. The last `keptEvents`
  events (6) are kept word for word.
- **Errors.** A turn fails with a word the app shows: `chat.model_unreachable` (the model couldn't
  be reached), `chat.model_said` (the provider refused, with its reason), `chat.model_silent` (the
  reply went quiet) or `chat.failed` (any other error from the model).

## Cloud models and your own servers

- **A key.** `New` finds the provider in catwalk's list (`Models`) and calls it with the key.
- **A sign-in.** An `Account` calls the provider's Responses or Chat Completions API with the
  person's access token in place of a key. Some accounts take only streamed replies, so xenon asks
  for a stream every time and keeps the last response when it wants the reply whole.
- **Your own server.** Add a server that speaks the OpenAI or Anthropic API by its http or https
  address. xenon asks it for its models, waiting 10 seconds at most, following no redirect (so a
  key never goes to another host) and reading at most 1 MiB. Leave the model empty to use the first
  one it lists; if it lists some, the model must be one of them. Ollama
  (`http://localhost:11434/v1`) and LM Studio (`http://localhost:1234/v1`) are offered as presets
  (`endpointPresets` in `xenon.jsonc`). Servers rarely say how much their model can read, so xenon
  assumes a 128,000-token window. The list of servers is kept in `endpoints.json`, readable only by
  you, and each key in the app's secrets (`bind/endpoints.go`).
- **Retries.** A model call that fails in passing, such as a connection reset mid-reply, is made
  again, up to 3 tries. Only the model call is made again, never a tool the reply called.
- **Waits.** Every call waits `waitSeconds` (20) at most for the reply to start, and a reply that
  then sends nothing for `silenceSeconds` (180) is ended. A model thinking hard still streams its
  thoughts, so it isn't cut off.

## A model on another device

A model on a computer can answer a phone's chats while the phone keeps the turn, its tools and the
chat. The phone's `Borrowed` agent is `Local`'s, with `lend.Client` in place of the socket: it calls
`http://llama/v1` as usual, and the client sends that to `/model/v1/…` on the lender, through the
network, so only the person's devices reach it. The lender (`lend.Lender`) passes on only chats
and the model list, never llama-server's other routes, and one borrowed call at a time, as
llama-server has one slot: its own chats wait behind one call at most.

Each device tells the others, in its state's `lends`, the model it lends: its ID, `ready`,
`starting` or `stopped`, its window once it runs, and `busy` while a borrowed call runs. Lending is
on by default, as only the person's own devices can borrow and only a model already running is
lent; `lending.set` turns it off. A borrowed model's window is the lender's, or 8,192 tokens until it says,
as when xenon starts; once it says another, the agent is built again, and a
running turn keeps the one it began with. The client turns how the lender fails into words: `chat.offline`, `chat.away` (gone
mid-reply, or `model.stopped_on` when the lender's state says its model stopped), `model.busy_on`, `model.stopped_on`, `model.not_lent`, and makes no retries.

## What exists when

One run: a local model chosen at launch, started, asked, stopped, started again, killed by the
system, then xenon stops.

```
                        1     2         3         4      5       6        7        8        9
Xenon, chats.db         ●━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━●
x.model (local)         ●━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━●
x.local.cancel                ●━━━━━━━━━━━━━━━━━━━━━━━━━━●        ●━━━━━━━━━━━━━━━●
llama-server, Server              ●━━━━━━━━━━━━━━━━━━━━━━●          ●━━━━━━━━━━━━━●
x.agent, watch                              ●━━━━━━━━━━━━●                ●━━━━━●
model files (disk)                ●━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━▶
Warm, in-memory chat                         ●                             ●
prompt.slot (disk)                            ●━━━━━━━━━━━━━━━━━━━━━━━━━━━●━━━━━━━━━━━━━━━━━━━━━━▶
x.agentErr              stopped starting    nil          stopped  starting nil      memory   memory
```

```
1 bind.New with a local model: startWith leaves it stopped (model.stopped)
2 "start_model", or "model" with this model: startLocal, then load downloads it (model.downloading)
3 llama-server answers: Local makes the Agent, use puts it in place; Warm, then Save writes prompt.slot
4 "send": chats asks ownAgent, the Agent answers through llama.sock
5 "stop_model": stopLocal cancels, which closes llama-server; model.stopped
6 "start_model": the files are there; Start restores prompt.slot
7 running again
8 the system kills llama-server: watch puts its word in place (model.closed_for_memory)
9 bind.Stop: chats end their turn, then closeLocal waits for llama-server to end
```

`●` on a disk row is a write or a read; `▶` means it stays past `bind.Stop`. A killed llama-server
can't remove its socket; the next `launch` does.

## The flow

```
 app                            bind                                         thinking / local
 New {model:{provider:"local"}} startWith: use(who, nil, model.stopped)
 "start_model" ───────────────▶ startLocal [local.mu]: cancel, model.starting
                                go load(ctx) ────────────────────────────▶  local.Download (percent)
                                ◀─ downloaded: x.agentErr = model.downloading{percent}
                                                                            local.Start: chip.json, Chips,
                                                                            launch, /health, /props, restore
                                                                            thinking.Local -> Agent
                                [local.mu] stopped meanwhile? nothing to do
                                failed: stopLocal, use(who, nil, its word)
                                ok: local.server; use(who, agent, nil); go watch; go Warm, Save
 "send" ──────────────────────▶ chats: ownAgent() -> Agent.Answer ────────▶ llama-server via llama.sock
 "stop_model" ────────────────▶ [local.mu] stopLocal; use(who, nil, model.stopped)
 llama-server killed ─────────▶ watch [local.mu]: still ours? stopLocal; use(who, nil, Server.Why())
                                a turn running then ends with chat.model_gone
 "model", a cloud model ──────▶ newAgent; only if it works: stopLocal, use(who, agent, nil)
 "model", another local model ▶ chooseLocal: stopLocal, startLocal
 "model", the same, thinkOn ──▶ chooseLocal: only the answerer changes; llama-server runs on
 Stop() ──────────────────────▶ cancel; wait for the turn; closeLocal
```

`localModel.mu` is taken before `x.mu`, never under it, so a load finishing, a stop and
llama-server ending never interleave between putting the agent in place and telling the app.

## States

```
          startWith, stop_model, "model" with a cloud model, Stop
      ┌──────────────────────────────────────────────────────────▶ stopped
      │                                                              │ start_model, or "model" with it
      │                                                              │ while another model is in use
      │                                                              ▼
 running ◀─────────── load ok ────────────────────────────────── starting (downloading N%)
      │                                                              │ load fails
      │ llama-server ended by itself                                 ▼
      └──────────────────────────────────────────────────────────▶ failed (why)
                                                                     │ start_model
                                                                     └──▶ starting

 starting ── stop_model ──▶ stopped
```

| State | `x.agentErr`, which `send` and `status` say | `sources`: the source in use |
|---|---|---|
| stopped | `model.stopped` | `kind:"local"`, `state:"stopped"` |
| starting | `model.starting`, or `model.downloading {percent}` | `state:"starting"`, `downloaded` |
| failed | a word from `local` (`model.no_room`, `model.no_llama`, `model.never_answered`, `model.crashed`, ...), or `model.didnt_start {why}` | `state:"failed"`, `why` |
| ended by itself | `model.closed_for_memory`, `model.crashed` or `model.ended` | `state:"failed"`, `why` |
| running | nil | `state:"ready"` |

`chats.takeOn` refuses a message with `x.agentErr`, so `send` says why the model can't answer.
The apps show `status` in the empty chat and the status line, with Start while the model is
stopped or failed and Stop while it starts; the AI page's row for it also stops it while it runs.

## iPhone

iOS lets an app start no other program, so llama-server is compiled into the app
(`llama/patches/ios/server.patch`). `runLocal` sets `Settings.Serve` to `serveOnApp`: Go sends
`serve_model {"args":[…]}`, the app's `ModelServer` runs it on a thread of its own, and calls
`model_ended {"why":…}` once it returns; stopping sends `stop_model_server {"port":…}`. The socket is
in the app's tmp folder, as its data folder is too deep for a socket's path.

## More

- llama-server's internals (tries, launch, socket, health, restore and Save, flags): [local/README.md](local/README.md).
- Fitting to the hardware (memory, threads, chips): [local/device/README.md](local/device/README.md).
- The tests: `local_test.go` (`TestLocalCapsTheReplyAndSaysWhenGone`), `agent_test.go`
  (`TestWarmSendsWhatAQuestionStartsWith`), `bind/local_test.go` (the lifecycle against a stand-in
  llama-server, a turn cut short, and choosing models), `bind/sources_test.go`.
