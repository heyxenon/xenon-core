# voice

Talk to xenon out loud, on the device. You tap the mic and talk; xenon asks your words in the chat as
if you had typed them and speaks the reply as it is written, in the device's own voice. Hearing runs
on sherpa-onnx. Nothing leaves the device.

## What it does

| Feature | What you notice | Code |
|---|---|---|
| [Getting ready](#getting-ready) | The first time, the voice models download | `download.go`, `bind/voice.go` |
| [Hearing your turn](#hearing-your-turn) | Your words show as you say them; it knows when you're done | `ears.go`, `turn.go` |
| [Talk mode](#talk-mode) | Your turn is asked in the chat, as if you had typed it | `talk.go` |
| [Speaking](#speaking) | The reply is spoken while it is still being written | `spoken.go`, `reply.go` |

## How it fits together

One turn, from your voice to its voice:

```
 app mic, 16 kHz
   │ Hear(pcm)
   ▼
 ears ─▶ voice detection ─▶ speech to text ─▶ heard lines ─▶ turn
                                  │                            │ 1 s after your last words
                                  ▼                            ▼
                          "heard" to the app           asked in the chat, as typing does
                                                               │ reply, as it is written
                                                               ▼
 app speaker ◀── "speak": the device's own voice ◀── cut into pieces to say
```

Who does what:

```
  app (Android, iPhone, Mac)              Go (this folder + bind/voice.go)
 ┌──────────────────────────┐   Hear(pcm)  ┌───────────────────────────────┐
 │ mic  16 kHz              │ ───────────▶ │ ears    voice detection,       │
 │ device voice             │   Played     │         speech to text         │
 │ mic button, heard line   │ ◀─────────── │ turn    when your turn is over │
 └──────────────────────────┘   events     │ talk    ask in the chat, speak │◀─▶ chats, as typing does
                                           └───────────────────────────────┘
  desktop apps (Windows, Linux) have no sound code: Go opens their mic (internal/desktop/audio.go);
  they show the reply without speaking it
```

The apps own the mic, the speaker and the screen. Go owns every decision.

| From the app | |
|---|---|
| `talk` | The mic button: talk in this chat, or stop |
| `stop` | The chat's Stop button also hushes xenon |
| `hear_file` | Hear a `.wav` or `.f32` as if from the mic, at its pace |
| `Hear(pcm)` | The mic's sound |
| `Played` | How much of what xenon said the person has heard, in characters |

| To the app | |
|---|---|
| `hearing` | `getting_ready` (n%), `ready` or `failed` {why} |
| `heard` | The words so far |
| `talk` | Talk is on or off in a chat |
| `speak`, `hush` | Speak with the device's own voice; stop speaking |

## Lifecycle

```
          mic button
   off ──────────────▶ getting ready ── models downloaded, opened ──▶ talking in the chat
    ▲   ("talk" on)     ("getting_ready" n%)                               │
    │                    │ fails: "failed"{why}                            ▼
    │                    ▼                                     your turn, heard line by line
    │                 says why                                             │ 1 s after your last words
    │                                                                      ▼
    │                                                         asked in the chat, as typing does
    │                                                                      │
    │                                                                      ▼
    │                                                         reply spoken as it is written
    │                                                                      │ all of it heard
    │                                                                      ▼
    └──── mic button again ("talk" off, "hush") ◀──────────── listening for your next turn
```

---

## Getting ready

Tapping the mic button gets hearing ready. The sound said while it gets ready, up to 5 s, is heard once
it is.

```
 "talk" on ─▶ download what's missing ─▶ open the models ─▶ "ready"
              ("getting_ready" n%)        │ fails
                                          ▼
                                      "failed" {why}; tried again at the next tap
```

- **Each model file** is pinned to a commit, a size and a SHA-256 in xenon.jsonc's `voice`, and
  downloaded on first use.
- **ONNX Runtime and sherpa-onnx ship with the app,** from `shared/hearing/build.sh`.

| Job | Model | Where it is kept |
|---|---|---|
| Speech or not | Silero VAD v5 | `<Dir>/voice/csukuangfj/vad/` |
| Speech to text | Moonshine Base (Tiny under 6 GB) | `<Dir>/voice/csukuangfj2/sherpa-onnx-moonshine-*/` |

Files: `download.go` (the pinned files, downloading them), `sherpa.go` (sherpa-onnx's C API, opened at
run time), `bind/voice.go` (getting ready).

## Hearing your turn

```
 mic ─▶ Silero VAD ─▶ a line starts ─ every 0.5 s: partial words ─▶ "heard"
                  └─▶ the line ends ─▶ Moonshine ─▶ the line's words ─▶ turn
 turn is over:  1 s after the last words, or at most 8 s while a line is still open
```

- **Moonshine Base hears;** devices under 6 GB get Moonshine Tiny.
- **A pause isn't the end** while hearing is still behind the mic: the words after it may be waiting.

Files: `ears.go` (voice detection, speech to text), `turn.go` (when the turn is over).

## Talk mode

Talk mode is a chat you speak in. The mic button starts it in the chat on screen, or in a new chat that
the event `talk` names. Tap it again to stop.

- **Your turn is asked in the chat,** exactly as if you had typed it.
- **"Stop", "never mind"…** as a whole turn stops the chat's reply and hushes xenon, as the Stop button
  does, instead of being asked.

Files: `talk.go`.

## Speaking

```
 reply, as written ─▶ NextSpeakable ─────▶ Speakable ─────▶ "speak" ─▶ the device's own voice
 ("turn", "step")     first: a clause      no code, link              (Android TextToSpeech,
                      or 8 words;          addresses or               AVSpeechSynthesizer)
                      then sentences       markdown                        │
                                                                           ▼
                                                          Played: how much the person heard
```

- **The first words go out early:** while nothing is being spoken, the reply's first clause or first
  eight words are spoken; after that, whole sentences. The rest goes once the reply is written.
- **Only the reply is spoken,** not its thoughts, and only in talk's chat.
- **While xenon speaks, talk doesn't listen:** the mic would hear its voice as yours. `Played` says how
  much you have heard; once you have heard it all, talk listens again.
- **Hushed** by "stop" said out loud, the Stop button, or turning talk off: what is said stops at once,
  and the rest of the reply isn't spoken.
- **Windows and Linux** don't speak the reply: their `Played` says all was heard.

Files: `spoken.go` (the reply cut into pieces), `reply.go` (speaking the reply, hushing).

---

## Settings

xenon.jsonc's `voice`, read into `Config` (`config.go`).

| Setting | Value | Why |
|---|---|---|
| `lowEndGB` | 6 | under it, Moonshine Tiny: Base is too slow there (owner, 2026-11-29) |
| `micQueue` | 100 | pieces of the mic's sound, 10-20 s of it, held while hearing is busy; past that new ones are dropped |
| `whileReadySeconds` | 5 | what you said while hearing got ready is heard once it is, so the first words aren't lost |
| `heldSeconds` | 30 | the sound kept, so a line is read from its start however long it runs |
| `partSeconds` | 0.5 | how often a line still being said is read, for the words shown as you speak |
| `preRollSeconds` | 0.3 | read before where voice detection heard a line start, so its first word is whole |
| `detectedSeconds` | 0.6 | voice detection hears speech about this late, so a line is read from this far back |
| `turnOverSeconds` | 1 | the quiet after your last words that ends your turn |
| `lineOpenSeconds` | 8 | while a line is still being said, the turn waits at most this long |
| `behindSeconds` | 0.1 | while sound is still queued, the turn isn't over yet: the words after a pause may be waiting there, so it looks again this soon |
| `filePieceSeconds` | 0.1 | `hear_file` hands a recording over in pieces this long, at the pace it was said, as a mic does |
| `fileQuietSeconds` | 1.5 | then this much quiet, more than `turnOverSeconds`, so the recording's turn ends |
| `earlyClauseLetters` | 12 | while xenon is quiet, a first clause at least this long is spoken before its sentence ends, so you hear the reply sooner; a shorter one ("Well,") is too short to stand alone |
| `earlyWords` | 8 | or the first this many words, if they come first, for a reply with no early comma |

`vad`, Silero VAD v5 as sherpa-onnx runs it:

| Setting | Value | Why |
|---|---|---|
| `threads` | 1 | Silero is small: one thread keeps up |
| `threshold` | 0.5 | how sure it must be that a window is speech: sherpa-onnx's default |
| `minSilenceSeconds` | 0.3 | the quiet that ends a line |
| `minSpeechSeconds` | 0.25 | shorter sounds aren't a line: a cough, a click |
| `maxSpeechSeconds` | 20 | a longer line is cut, so it is read before Ears' held sound runs out |
| `window` | 512 | samples it hears at a time, as Silero v5 wants at 16 kHz |
| `bufferSeconds` | 30 | the sound it holds while a line goes on |

`speechToText`, Moonshine as sherpa-onnx runs it:

| Setting | Value | Why |
|---|---|---|
| `threads` | 2 | the threads it reads a line with; on the Mac a line takes under a tenth of its length |
| `quietPeak` | 0.2 | -14 dBFS: speech whose loudest sample is quieter is brought up to it, as Moonshine says the same words over and over on quiet speech |
| `padSeconds` | 0.25 | quiet added after each line, as sound that stops mid-word sets it repeating too |

---

## Files

| File | Feature | What it does |
|---|---|---|
| `bind/voice.go` | all | The door: the calls, the mic queue, getting ready |
| `download.go` | Getting ready | The pinned model files, and downloading them |
| `sherpa.go` | Getting ready | sherpa-onnx's C API, opened at run time |
| `ears.go` | Hearing | 30 s of sound; voice detection and speech to text |
| `turn.go` | Hearing | When the turn is over; stop words |
| `talk.go` | Talk mode | Ask in the chat, or stop it; not while xenon speaks |
| `spoken.go` | Speaking | The reply cut into pieces to speak |
| `reply.go` | Speaking | Speak the reply in the device's own voice; hush |
| `config.go` | all | xenon.jsonc's `voice`: the models, how hearing hears, how soon a reply is spoken |
| `internal/desktop/audio.go` | all, desktop | The desktop mic (malgo); `Played`, as desktops don't speak |
| `internal/sound` | all | Reading a recording; the apps' float32 samples |
| `internal/libs` | Getting ready | Where an app ships a shared library |

## Tests

No sound is played: speakers are fakes and mics are files. Tests that need the models skip unless `XENON_VOICE` (the
models) and `XENON_VOICE_LIBS` (ONNX Runtime, sherpa-onnx) are set. With `XENON_CLIPS` (recorded asks
and their words) they log the word error rate and how soon each line is ready.
