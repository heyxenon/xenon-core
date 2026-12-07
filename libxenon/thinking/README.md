# thinking

`thinking` answers what the person says: one model, in the cloud or on this device, run through
Google's ADK with the device's tools. This page follows a model on this device through xenon, from
the moment it is chosen to the moment xenon stops. Code is named by symbol, so it stays true as
lines move.

Paths: this folder's files are bare (`agent.go`), then `local/…`, `bind/…` and `chats/…` (all under
`shared/libxenon`).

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
| `agent.go` | `Agent`: one model's llmagent and runner over the chats store; `Answer` runs a turn; `Warm` reads the prompt in ahead. A turn cut short (stopped, failed, or killed with the app) answers each tool call it left open with `{"error":"interrupted"}`, under an ID made from the call's, so the chat stays what the model is sent; a cut turn's tools never run again by themselves. |
| `compact.go` | Compaction between turns: once the turns before the latest reached `compactTokens`, or `compactAt` of the window if sooner, they are summarized into one compaction, which takes the previous one on and notes the events it newly covers, so events merged in later from another device still reach the model. Only a turn that alone nears the window compacts while it runs |
| `local.go` | `Local`: an `Agent` for the model a `local.Server` runs, its reply capped, with `persona-small.md`; `gone` turns a broken connection into `chat.model_gone` |
| `request.go` | `Request`: the exact body a turn would send the model on this device, from a dry run on a copy of the chat kept in memory; `capture`, in `Local`'s client, keeps it instead of sending it. Voice drafts the reply with it (`voice/README.md#answering-early`) |
| `model.go` | `Models`: catwalk's providers that take a key; `find`, `modelFor` |
| `config.go` | `Config` (xenon.jsonc's `thinking`, with `localModels`, plus per-device fields), `toolsFor`, `Model` |
| `pictures.go` | keeps each image a tool returns as a file named by its hash (`chats`' `pictures` folder), leaves a note of it in the stored result, and shows the model the newest of them on every request, rebuilt from the chat |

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
      │                                                              │ start_model, "model" with it
      │                                                              ▼
 running ◀─────────── load ok ────────────────────────────────── starting (downloading N%)
      │                                                              │ load fails
      │ llama-server ended by itself                                 ▼
      └──────────────────────────────────────────────────────────▶ failed (why)
                                                                     │ start_model
                                                                     └──▶ starting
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
(`shared/llama/patches/ios/server.patch`). `runLocal` sets `Settings.Serve` to `serveOnApp`: Go sends
`serve_model {"args":[…]}`, the app's `ModelServer` runs it on a thread of its own, and calls
`model_ended {"why":…}` once it returns; stopping sends `stop_model_server {"port":…}`. The socket is
in the app's tmp folder, as its data folder is too deep for a socket's path.

## More

- llama-server's internals (tries, launch, socket, health, restore and Save, flags): [local/README.md](local/README.md).
- Fitting to the hardware (memory, phone window, threads, chips): [local/device/README.md](local/device/README.md).
- The tests: `local_test.go` (`TestLocalCapsTheReplyAndSaysWhenGone`), `agent_test.go`
  (`TestWarmSendsWhatAQuestionStartsWith`), `bind/local_test.go` (the lifecycle against a stand-in
  llama-server, a turn cut short, and choosing models), `bind/sources_test.go`.
