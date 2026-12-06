# voice

Talk to xenon out loud, on the device. You say "Hey xenon", or tap the mic, and talk; xenon asks your
words in the chat as if you had typed them and speaks the reply as it is written, in the device's own voice, or
in a natural voice if you turn it on. It answers only your voice. With the model on this device, it reads your
words in while you talk, so the answer starts sooner. Talk over it and it stops to listen. Hearing runs on sherpa-onnx,
the natural voice on a second `llama-server`. Nothing leaves the device.

## What it does

| Feature | What you notice | Code |
|---|---|---|
| [Getting ready](#getting-ready) | The first time, the voice models download | `download.go`, `bind/voice.go` |
| [Wake word](#the-wake-word-in-two-stages) | Say "Hey xenon" and it listens; what you say after it in the same breath is your ask | `wake.go`, `ears.go` |
| [Only my voice](#only-my-voice) | It answers you, not someone else in the room | `owner.go`, `talk.go`, `bind/voice.go` |
| [Hearing your turn](#hearing-your-turn) | Your words show as you say them; it knows when you're done | `ears.go`, `turn.go` |
| [Talk mode](#talk-mode) | Your turn is asked in the chat, as if you had typed it; after a wake it waits 5 s for a follow-up | `talk.go` |
| [Answering early](#answering-early) | With the model on this device, the reply starts as soon as you stop | `ahead.go`, `talk.go`, `thinking/request.go` |
| [Speaking](#speaking) | The reply is spoken while it is still being written | `spoken.go`, `reply.go`, `speak.go` |
| [Natural voice](#natural-voice) | A switch speaks replies in a natural voice; off, the device's own, and its memory is freed | `bind/voice.go`, `reply.go`, `internal/desktop/speak.go` |
| [Cutting in](#cutting-in) | Talk over it to stop it; it doesn't hear itself | `turn.go`, `talk.go`, `reply.go` |
| [Talking to another device](#talking-to-another-device) | With the chats answered on another device, it hears you and speaks to you, and your phone only plays | `talkto/`, `bind/voice.go` |
| [In the background](#in-the-background) | The wake word and talking keep going behind Home or locked, where the device allows | the apps |

## How it fits together

One turn, from your voice to its voice:

```
 app mic, 16 kHz
   │ Hear(pcm)
   ▼
 ears ─┬─▶ wake word ─▶ owner check, lenient ─────────────▶ talk starts
       │                                                        │
       └─▶ voice detection ─▶ speech to text ─▶ heard lines ─▶ turn ─▶ each line read, a pause drafted,
                                    │                           │       into the model on this device
                                    │                           │ 1 s after your last words
                                    ▼                           ▼
                            "heard" to the app          owner check, strict
                                                               │
                                                               ▼
                                                        asked in the chat, as typing does
                                                        (answered from the draft, if nothing came after it)
                                                               │ reply, as it is written
                                                               ▼
 app ◀── the "speak" event: the device's own voice ◀────────── cut into pieces to say
       (or with the natural voice on: Speech, 24 kHz ◀── Pocket on voice.sock)
```

Who does what:

```
  app (Android, iPhone, Mac)              Go (this folder + bind/voice.go)
 ┌──────────────────────────┐   Hear(pcm)  ┌───────────────────────────────┐
 │ mic  16 kHz              │ ───────────▶ │ ears    wake word, voice       │
 │ speaker 24 kHz           │   Played     │         detection, speech to   │
 │ device voice             │ ◀─────────── │         text, voiceprints      │
 │ mic button, heard line,  │   Speech     │ turn    when your turn is over │
 │ Voice section, teaching  │   events     │ talk    ask, speak, cut-in     │◀─▶ chats, as typing does
 └──────────────────────────┘              │ ahead   read while you talk    │──▶ llama.sock: the model on this device
                                           └───────────────────────────────┘
                                                           │ POST /tts
                                                           ▼
                                           voice.sock: Pocket on its own llama-server,
                                           while the natural voice is on
  desktop apps (Windows, Linux) have no sound code: Go opens their mic and speaker
  (internal/desktop/audio.go), the mic through Windows' echo cancelling, and speaks in the
  computer's own voice (internal/desktop/speak.go)
```

The apps own the mic, the speaker and the screen. Go owns every decision.

| From the app | |
|---|---|
| `hearing` | `wake`: listen for "Hey xenon"; `chat`: the chat on screen, which a wake talks in; `cancelsEcho: true`: the app's mic cancels the echo of xenon's voice; `anyone: true`: answer anyone's voice, not only the owner's; `natural: true`: speak in the natural voice. Told again each time the mic opens, which starts the wake word over |
| `teach` | `on: true`: teach xenon the owner's voice, from the start; `on: false` stops. Answers `phrases`, `sentences` and `of` (all of them), for the app's steps |
| `talk` | The mic button: talk in this chat, or stop; refused, like `wake`, until the owner's voice is taught, unless `anyone` |
| `stop` | The chat's Stop button also hushes xenon |
| `hear_file` | Hear a `.wav` or `.f32` as if from the mic, at its pace |
| `Hear(pcm)` | The mic's sound |
| `Played` | How much of what xenon said the person has heard: samples of `Speech`, characters of `speak` |

| To the app | |
|---|---|
| `hearing` | `getting_ready` (n%), `ready` or `failed` {why}, for hearing and then the natural voice; also `failed` on a desktop that can't speak in its own voice |
| `woke` | "Hey xenon" was heard: talk is on in `chat` |
| `not_owner` | A wake or a turn wasn't the owner's voice, `score` this alike, and was dropped |
| `taught` | Teaching kept a take: `takes` of `of`; `read`, the sentence to read out next; `why` it couldn't be kept |
| `owner` | Whether the owner's voice is `taught`, and `takes` of `of` kept: after each `hearing` call, a `teach` from the start, and each take |
| `heard` | The words so far |
| `talk` | Talk is on or off in a chat |
| `Speech(pcm)` | The natural voice's sound, 24 kHz, in order with the events |
| `speak`, `hush` | Speak with the device's own voice; stop speaking |
| `speaking` | `on`: xenon speaks, in either voice, until the person has heard it all or it is hushed; `off` |

## Lifecycle

```
   off ── hearing{wake:true}, or the mic button ("talk" on) ──▶ getting ready ("getting_ready" n%)
    ▲                                                               │ fails: "failed"{why}, says why
    │                                                               │ models downloaded, opened
    │                       ┌───────────────────────────────────────┤
    │                       ▼ wake on                               ▼ mic button
    │          listening for "Hey xenon" ── yours ("woke") ────────▶ talking in a chat
    │                       ▲                                       │
    │                       │                                       ▼
    │                       │                          your turn, heard line by line
    │                       │                           (each line read ahead, with the model here)
    │                       │                                       │ 1 s after your last words
    │                       │                                       ▼
    │                       │                          asked in the chat, if it's your voice
    │                       │                                       │
    │                       │                                       ▼
    │                       │                          reply spoken as it is written
    │                       │                           (you can cut in at any time)
    │                       │                                       │ all of it heard
    │                       │                                       ▼
    │                       │                          listening for your next turn
    │                       │  after a wake: 5 s with nothing       │
    │                       └───── said, written or spoken ◀────────┤
    │                                                               │
    └── mic button again ("talk" off, "hush"); with wake on, ◀──────┘
        back to listening for "Hey xenon"
```

---

## Getting ready

Turning the wake word on, or tapping the mic button, gets hearing ready. The sound said while it gets
ready, up to 5 s, is heard once it is.

```
 "talk" on, or hearing{wake:true}
   ─▶ download what's missing ─▶ open the models ─▶ "ready" ─▶ with the natural voice on: Pocket (see Natural voice)
      ("getting_ready" n%)        │ fails
                                  ▼
                              "failed" {why}; tried again at the next call
```

- **Each model file** is pinned to a commit, a size and a SHA-256 in xenon.jsonc's `voice`, and
  downloaded on first use.
- **Pocket starts after hearing is ready,** with the natural voice on ([Natural voice](#natural-voice)).
- **ONNX Runtime and sherpa-onnx ship with the app,** from `shared/hearing/build.sh`.

| Job | Model | Where it is kept |
|---|---|---|
| Speech or not | Silero VAD v5 | `<Dir>/voice/csukuangfj/vad/` |
| Speech to text | Moonshine Base (Tiny under 6 GB) | `<Dir>/voice/csukuangfj2/sherpa-onnx-moonshine-*/` |
| Wake word | xenon-wake: front end, tcn-l (tcn-m under 6 GB), conformer | `<Dir>/voice/FrozenWolf/xenon-wake/` |
| Your voice | WeSpeaker ResNet34 | `<Dir>/voice/csukuangfj/speaker-embedding-models/` |
| Natural voice, when on | Pocket TTS, Q4 plus its voices' mmproj | `<Dir>/voice/FrozenWolf/xenon-voices/` |

Files: `download.go` (the pinned files, downloading them), `sherpa.go` (sherpa-onnx's C API, opened at
run time), `bind/voice.go` (getting ready).

## The wake word, in two stages

"Hey xenon" is checked in two stages: a cheap one always on, and a careful one only when the cheap one
fires.

```
 every 20 ms   frontend.onnx ─▶ small detector (tcn-l; tcn-m on low-end)   cheap, always on
                                     │ score ≥ its threshold
                                     ▼
 on a fire     conformer on the last ~2 s, 6 windows                       careful, rare
                                     │ max ≥ 1.5 with the owner check on; 2.25 when anyone may wake it
                                     ▼
 owner check   your voice, lenient (see Only my voice)
                                     │
                                     ▼
               woke ─▶ talk starts; what you said right after the phrase is the start of the ask
```

- **thresholds.json is the models' contract,** from their repo: each stage's model and threshold, at
  most one fire every 2 s and none in the first 1.5 s, and the checker's 6 windows around a fire. A
  low-end device takes its `low_end` detector and thresholds. Its notes measure 0.63 false wakes a day
  on 345 h of test speech.
- **One breath:** Ears keeps the last 30 s of sound, and after a wake listens from where the detector
  fired, so "Hey xenon, what's the time" asks "what's the time". The wake word at the start of the
  words heard is dropped, as speech to text spells it.
- **Talk by a wake** starts in the chat on screen, or a new one, and the event `woke` names it. On the
  Mac, Windows and Linux it opens the quick-ask panel there. Said while talk is on, a wake stays in its
  chat.
- **Never deaf around its own voice:** while it is on, the wake word hears everything, xenon's voice
  too, as starting over leaves it deaf for 1.5 s. A wake phrase that overlaps xenon's voice, or its
  echo, is xenon heard back and is dropped. It starts over each time the app tells `hearing` again, as
  when the mic opens again.
- **The switch** is the Model page's Voice section, remembered on the device. The mic is open while it
  is on: on Android untouched, as speech recognition hears, which the wake word needs, and through the
  call echo cancelling only while talking, reopening when that changes. While Android silences the mic,
  as for a call, nothing is sent, and the app tells `hearing` again once the sound comes back. The
  iPhone listens for "Hey xenon" only while xenon is open.
- **If the wake models fail** while hearing, `hearing` says `failed` with "I stopped hearing you".

Files: `wake.go` (the two stages), `ears.go` (the 30 s of sound, the checker's score with the owner check
on, listening after a wake), `talk.go` (a wake's talk), `bind/voice.go` (`hearing`, `woke`).

## Only my voice

With "Answer only my voice" on, the default, xenon answers only the voice it was taught. Off, the app
sends `anyone: true`, and anyone may wake xenon and ask.

About 2 s of "Hey xenon" is too little to tell voices apart well, so xenon checks twice: leniently when
it wakes, and strictly on the whole turn before anything is asked.

```
 teaching   "Hey xenon" ×3       ──▶ 3 phrase voiceprints     ┐
            2 sentences read out ──▶ 2 sentence voiceprints   ┴─▶ owner.json      each take: "taught"

 wake       the phrase (~2 s)          vs the phrases                ≥ 0.58  ─▶ talk starts
 ask        the phrase + what you said vs the phrases and sentences  ≥ 0.81  ─▶ asked in the chat
                                                                     below   ─▶ dropped, "not_owner"
```

- **Teaching** is the `teach` call; `on: true` starts over. The wake word hears "Hey xenon" three times,
  then you read out two sentences, each a line of at least 2 s; `taught` says `takes` of `of` after each,
  and `read`, the sentence to read next. The takes are kept in `owner.json`, as
  `{"phrase":[...],"sentence":[...]}`; one that can't be kept says why (`not_kept`). `owner` tells the
  apps whether it is taught, so they keep no copy of their own.
- **The wake and talk wait for teaching:** with the check on and nobody taught, `hearing` refuses `wake`,
  and `talk` refuses `on`, with "Teach xenon your voice first", and the apps start teaching right there;
  once it is done, they turn the wake on again.
- **A voiceprint** is WeSpeaker ResNet34's summary of how a voice sounds. **Alike** is the cosine to the
  closest taught print, or to their average (each counted the same however loud or long), whichever is
  closer.
- **Measured on 80 LibriSpeech speakers** (`TestOwnerTellsVoicesApart`, 79 with recordings enough to
  teach and check): at these thresholds you fail each check about 2% of the time (the wake 2.1%, the ask
  1.7%); other people pass the wake about 40% of the time (39.6%) and the ask about 2% (2.2%).
- **Every turn is checked,** whether a wake or the mic button started talk: its sound from the wake
  phrase on, without the lines that were xenon's own voice heard back. One that isn't yours is dropped,
  and `not_owner` says how alike it was, as does the log, for wakes too. "Stop" is never checked.
- **The wake checker is laxer with the check on:** 1.5 instead of thresholds.json's 2.25, as the owner
  check turns other voices away.
- **`anyone`** answers everyone.

Files: `owner.go` (your voice as taught, teaching it, the two checks), `ears.go` (voiceprints, the
phrase's sound), `sherpa.go` (WeSpeaker), `talk.go` (the turn's sound, checked before it is asked),
`bind/voice.go` (`teach`, `taught`, `owner.json`, the checks with `not_owner`).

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

Talk mode is a chat you speak in. "Hey xenon" or the mic button starts it in the chat on screen, or in a
new chat that the event `talk` names. Tap the mic button again to stop.

- **Your turn is asked in the chat,** exactly as if you had typed it, once the owner check knows your
  voice ([Only my voice](#only-my-voice)).
- **After a wake,** talk ends 5 s after nothing is said, written or spoken, so you can follow up without
  "Hey xenon" again. Talk the mic button started has no such end.
- **"Stop", "never mind"…** as a whole turn stops the chat's reply and hushes xenon, as the Stop button
  does, instead of being asked.

Files: `talk.go`.

## Answering early

With the model on this device, talk reads your words into its `llama-server` while you talk, so the
answer starts sooner. A model on another device or in the cloud just gets the ask.

```
 you:        "what's on my"   "calendar tomorrow"   (pause)                       +1 s: turn over
                   │                  │                │                               │
 each line:    Read(line 1)      Read(lines 1-2)       │                               │
               the turn's prompt, cut after your words, read into llama-server's cache
                                                       ▼                               │
 at a pause:                                   Draft(lines 1-2) ── reply written ahead │
                                                       │                               ▼
 the turn:                                             └── same request? answered from the draft at once
                                                           anything newer said? the draft is dropped
```

- **Read** turns the exact request the turn would send (`thinking.Agent.Request`) into its prompt
  (`/apply-template`), cuts it after your words and reads it with `n_predict 0`. When the turn comes,
  llama-server has only its last few tokens left to read.
- **Draft** sends that same request at a pause, its fields added at its end, with `draft: true`, the
  turn's pause as `deadline_ms`, `draftStartTokens` as `admit_tokens` and `draftSliceSeconds` as
  `slice_ms`. llama-server refuses it, with 503, if it couldn't start the reply before the turn is
  asked. If the turn's request is the draft's byte for byte, it is answered from the draft's record.
- **Drafts need our `speculative-draft.patch`,** which `shared/llama/build.sh` applies to every
  llama-server it builds; talk drafts only when `GET /props` has `"draft"`. Reading needs no patch.
- **`Request` is a dry run:** the turn runs on a copy of the chat kept in memory, and its request to
  the model is kept instead of sent. A turn that would compact the chat first asks for something else,
  and its draft is simply not answered from.
- **Only a head start:** one read at a time, the newest words next; a read or draft that fails is let
  go, and the turn is asked as always.

Files: `ahead.go` (reading and drafting), `talk.go` (when), `thinking/request.go` (the turn's exact
request), `bind/local.go` (the model on this device, while it answers this device's chats).

## Speaking

```
 reply tokens ─▶ NextSpeakable ─▶ Speakable ─┬─▶ event "speak": the device's own voice ────────────┐
   (as written)   first: a clause   no code,  │                                                     ▼
                  or 8 words;       links or  └─▶ natural voice on and ready: POST /tts ─────────▶ app speaker
                  then sentences    markdown       on voice.sock, 24 kHz pcm streamed,              │
                                                   whole samples only                               ▼
                                                                                   Played: how much was heard
```

- **The first words go out early:** while nothing is being spoken, the reply's first clause or first
  eight words are spoken; after that, whole sentences. The rest goes once the reply is written.
- **Only the reply is spoken,** not its thoughts, and only in talk's chat.
- **Pocket TTS** runs on its own `llama-server` with one voice, `alba`, one piece after the other; its
  sound streams to the app's speaker as it is made. On Android it runs on the CPU, because not every
  phone's NPU or GPU opens it.
- **The device's own voice speaks** (the `speak` event: Android TextToSpeech, AVSpeechSynthesizer,
  speech-dispatcher, Windows' speech synthesizer); with the natural voice on, until Pocket is ready, and
  if it stops or fails. The switch to Pocket waits until you have heard all the device voice said, so it
  never cuts it off.
- **`Played` says how much you have heard;** xenon is speaking until you have heard it all. `speaking`
  tells the app when that starts and ends, so it can show it, and that you can cut in.
- **Hushed** by cutting in, "stop" said out loud, the Stop button, or turning talk off: what is said
  stops at once, and the rest of the reply isn't spoken.
- **Windows and Linux:** Go speaks for their apps: Pocket on their speaker, and `speak` in the
  computer's own voice ([Natural voice](#natural-voice)).

Files: `spoken.go` (the reply cut into pieces), `reply.go` (speaking the reply in either voice,
hushing), `speak.go` (Pocket's streamed `/tts`), `internal/desktop/audio.go` (the desktop speaker).

## Natural voice

Replies are spoken in the device's own voice. "Speak in a natural voice", a switch in the Model page's
Voice section, speaks them in Pocket TTS instead. The app remembers it and sends `natural` in
`hearing`; Go starts and stops Pocket.

```
 hearing{natural:true} ─▶ hearing ready? ─▶ download Pocket if missing ─▶ its llama-server on voice.sock
                            │ not yet:       ("getting_ready" n%)         ─▶ "ready", say "Hi." ─▶ talk speaks with it
                            ▼ starts at "ready"
 meanwhile, or if Pocket fails or ends: the device's own voice ("speak"); fails or ends: "failed" {why}

 hearing{natural:false} ─▶ the download or start stopped, or llama-server closed, its memory freed
                        ─▶ talk speaks in the device's own voice again
```

- **Off by default,** as Pocket costs 106 MB to download and a second `llama-server` in memory.
- **Starts once hearing is ready,** so a device that never talks never downloads it, and is warmed up
  with "Hi.", so its first reply has no extra delay. Turned on again, it waits for the `llama-server`
  before to end, as both listen on `voice.sock`.
- **If Pocket fails** to download or start, or its `llama-server` ends by itself, `hearing` says
  `failed` with "The natural voice stopped working", and why goes to the log. Turning the switch off
  and on tries again.
- **The iPhone** shows no switch, and Go never starts Pocket there: it speaks in its own voice for now.
- **The desktops' own voice:** Go says `speak` through `spd-say --wait` (speech-dispatcher) on Linux and
  Windows' speech synthesizer (System.Speech, through PowerShell, no window) on Windows, a piece at a
  time; `Played` counts a piece's characters once it is said. A hush ends the piece being said, and on
  Linux cancels what speech-dispatcher still says.
- **No speech program** (`spd-say` not installed): once hearing is ready, with the natural voice off,
  `hearing` says `failed` with "I can't speak in this computer's own voice"; its pieces count as heard,
  so talk doesn't wait for them.

Files: `bind/voice.go` (`natural`, starting and stopping Pocket, `cant_speak`, `no_natural`), `reply.go` (`SetVoice`),
`internal/desktop/speak.go` (the desktops' own voice), `speak_other.go`, `speak_windows.go` (its
program on each system), the apps' Voice sections (the switch).

## Cutting in

```
 xenon says:      "Sure. The weather in Paris is sunny and warm today. Tomorrow brings rain."
                                    ▲ Played: heard up to here
 you, over it:    "hold on" ─▶ two words, not xenon's own ─▶ "hush"
 your turn:       "hold on, what about Rome?" ─▶ the reply's turn stopped, then asked as
                  (I stopped you before I heard: "in Paris is sunny and warm today. Tomorrow brings rain. <the rest written>")

                  hold on, what about Rome?
```

- **Two words while xenon speaks** that aren't its own words cut it off (`hush`). The reply they cut
  off, if it is still being written, is stopped first, so your ask is answered now.
- **Own words:** a line is xenon's own echo if at least 70% of its words were spoken by xenon in the
  last 4 s; it is dropped. For its echo, xenon counts as speaking until 350 ms after its voice stops.
- **What you missed:** `Played` says how much was actually heard. The unheard rest of what was said,
  from the word being said, and of the reply still being written goes with your next ask, so the model
  knows what you missed.
- **Echo cancelling:** the app says whether its mic cancels echo (`hearing`); on desktops Go's own mic
  says it. One that does hears you over xenon's voice. One that doesn't pauses hearing while the
  device's own voice, or its echo, may be heard; over the natural voice, own words are enough.

```
                 what xenon plays (the far end)           what the mic hears
 Android   call: device voice + natural voice ───▶ phone's call canceller ─┐
           natural voice, as written to the speaker ──▶ WebRTC AEC3 (Echo) ─┴─▶ Go
 Apple     both voices, one audio engine ─────────▶ voice processing ────────▶ Go
 Windows   all the default speaker plays ─────────▶ Voice Capture DSP ───────▶ Go
 Linux     PulseAudio/PipeWire echo-cancel filter, where loaded; else deaf while any voice speaks
```

- **Android** opens the mic through the call echo canceller while talking and plays both voices as a
  call, so the canceller hears them. On top, WebRTC's own canceller (AEC3, with its high-pass filter
  and moderate noise suppression) is told the natural voice's sound as it goes to the speaker, as
  phones' call cancellers range from missing to weak. The device voice's sound reaches the app well
  before it plays, by more than AEC3 follows, so it has the phone's canceller alone, and where the
  phone has none, hearing pauses for it.
  One change from WebRTC's defaults: until AEC3 has learned how loud xenon's voice comes back, it takes
  3% of it to, not all; with all, it wipes out the person cutting in wherever little comes back, as
  behind the phone's canceller or with a headset. Measured on files, the asks of `XENON_CLIPS` mixed
  3 s into a 13 s reply's echo through a made-up room, word error rate over the whole mix (2.8% for
  the asks alone):

  | Echo against the ask | No canceller | AEC3 as it comes | AEC3 as xenon sets it |
  |---|---|---|---|
  | 5 dB louder | 199% | 68% | 67% |
  | as loud | 169% | 54% | 58% |
  | 10 dB quieter | 127% | 21% | 20% |
  | 20 dB quieter | 85% | 9.4% | 10.5% |
  | 30 dB quieter | 46% | 7.7% | 7.7% |
  | 40 dB quieter | 4.4% | 13% | 8.8% |
  | 60 dB quieter | 4.4% | 40% | 9.4% |
- **Apple** turns on voice processing and plays both voices through the same audio engine.
- **Windows:** Go hears through the Voice Capture DSP, the system's canceller for calls, which takes
  out all the default speaker plays: both voices, as PowerShell's speech plays there too.
- **Linux** asks PulseAudio (and PipeWire's pulse layer) for its echo-cancel filter as the mic opens,
  and counts on it only where `pactl` lists the echo-cancel module; without it, xenon stops hearing
  while any voice speaks, the natural voice included.

Files: `turn.go` (own words, cut-in, what was missed), `talk.go` (cut-in, the missed told with the next
ask), `reply.go` (what was heard, the echo), `bind/voice.go` (the `hearing` call),
`internal/desktop/listen_*.go` and `internal/echomic` (the desktops' echo cancelling), Android's
`Echo.kt` and `cpp/echo.cpp`.

## Talking to another device

When your chats are answered by another of your devices, say your Mac, talking on a phone sends
your voice to the Mac. The Mac hears you, answers, and speaks; its voice plays on the phone. The
phone needs no models to hear, and the Mac does everything it does for its own mic: reading ahead, speaking while the
reply is written, cutting in, the owner check. The apps change nothing: they play what Go hands them.

```
 phone mic ─ 40 ms frames ─▶ peer link ─▶ the Mac's pipeline, as if from its own mic
 phone app ◀─ events, natural voice ◀──── (hearing, talk, speaking, hush, not_owner)
```

- **It starts** with the mic button, or "Hey xenon", which the phone still hears for itself, since the wake word is cheap.
  A wake sends its phrase and what follows, so the Mac hears the whole breath.
- **The Mac checks your voice** as taught on the phone, which the phone sends along: it is the phone's mic
  the voice sounds through.
- **The reply** comes back as events. The natural voice, if the Mac has it on, streams as sound; otherwise the
  Mac sends text, and the phone says it in its own voice, as the OS voice can't stream.
- **Cutting in** works as on one device: the phone's mic cancels the echo, as it plays the voice, and says how much it played;
  the Mac hushes, stops writing, and tells the model what you missed. The Stop button hushes the Mac too.
- **If it goes wrong** you get a word: the device can't be reached, is busy with its own person, was lost, or
  stopped answering. The Mac tells the phone it is still there every `beatSeconds`.
- **Raw sound crosses:** 64 KB/s up, 96 KB/s back. Fine on a tailnet; 16-bit halves it, and Opus is the step after.
  Measured in one process with the real models, a 3.9 s ask is heard 0 to 0.1 s later through the link than on the Mac itself;
  the wire adds the tailnet's latency and a frame.
- **The Wear OS watch** talks only this way: its mic button sends your voice to the device picked in its Devices, and
  it plays what comes back. It has no models, so it can't learn your voice, and that device answers anyone through it.
- **The Apple Watch** does the same from its Rust core (`apple/WatchCore/src/talk.rs` speaks this wire), and its mic
  cancels the echo of what it plays, so a spoken "Stop" works there too.

Files: `talkto/` (`wire.go` what crosses, `caller.go` the phone, `listener.go` the Mac), `bind/voice.go`
(the phone's talk call and wake, the Mac's guest).

## In the background

```
 Android, behind Home or locked:
   wake on ─▶ xenon's foreground service takes the mic type ─▶ notice: "Listening for 'Hey xenon'"
                │ Android refuses it (restarted from the background)      tap: talk   Stop listening
                ▼
              notice: "Tap to listen for 'Hey xenon' again" ─▶ xenon in front ─▶ listening again

 iPhone: Home ─▶ the wake word stops; talking goes on.   "Hey Siri, talk to xenon" ─▶ xenon opens talking
```

| Device | Wake word | Talk |
|---|---|---|
| Android | Behind Home and when locked. The mic is held by xenon's foreground service, with the microphone type, and its notice says how xenon listens ("Listening for 'Hey xenon'", "Listening…", "Speaking"): a tap talks, Stop listening stops it all. After a restart Android won't give the mic from the background, so the notice says "Tap to listen for 'Hey xenon' again", and xenon listens once it is in front. | Same service. |
| iPhone | Only while xenon is open: iOS doesn't let an app start the mic from the background. | Keeps going behind Home (the audio background mode). "Talk to xenon" in Siri, Shortcuts and the Action button opens xenon talking. |
| Mac | While the switch is on, with App Nap held off while the mic is open. | Yes |
| Windows, Linux | While the switch is on: Go opens the mic itself, whatever is on screen. | Yes |

Nothing here is in Go: hearing is the same wherever the app is.

Files: `android/app/.../voice/VoiceService.kt` (the mic in the foreground service, the notice),
`android/shared/.../Running.kt` (the service's types and notice), `MainActivity.kt` (listening again in
front, the notice's tap), `apple/Phone/TalkIntent.swift` (Siri and Shortcuts), `apple/Shared/Voice/Voice.swift`
(App Nap, "Talk to xenon").

---

## Settings

xenon.jsonc's `voice`, read into `Config` (`config.go`).

| Setting | Value | Why |
|---|---|---|
| `lowEndGB` | 6 | under it, Moonshine Tiny: Base is too slow there (owner, 2026-11-29) |
| `micQueue` | 100 | pieces of the mic's sound, 10-20 s of it, held while hearing is busy; past that new ones are dropped |
| `whileReadySeconds` | 5 | what you said while hearing got ready is heard once it is, so the first words aren't lost |
| `heldSeconds` | 30 | the sound kept, so a line is read from its start however long it runs, and the words said right after a wake are there to hear |
| `partSeconds` | 0.5 | how often a line still being said is read, for the words shown as you speak |
| `preRollSeconds` | 0.3 | read before where voice detection heard a line start, so its first word is whole |
| `detectedSeconds` | 0.6 | voice detection hears speech about this late, so a line is read from this far back |
| `turnOverSeconds` | 1 | the quiet after your last words that ends your turn |
| `lineOpenSeconds` | 8 | while a line is still being said, the turn waits at most this long |
| `behindSeconds` | 0.1 | while sound is still queued, the turn isn't over yet: the words after a pause may be waiting there, so it looks again this soon |
| `filePieceSeconds` | 0.1 | `hear_file` hands a recording over in pieces this long, at the pace it was said, as a mic does |
| `fileQuietSeconds` | 1.5 | then this much quiet, more than `turnOverSeconds`, so the recording's turn ends |
| `followUpSeconds` | 5 | after a wake, a follow-up needs no "Hey xenon"; this long with nothing said, written or spoken ends the talk (owner, 2026-11-29: as in the proof of concept) |
| `earlyClauseLetters` | 12 | while xenon is quiet, a first clause at least this long is spoken before its sentence ends, so you hear the reply sooner; a shorter one ("Well,") is too short to stand alone |
| `earlyWords` | 8 | or the first this many words, if they come first, for a reply with no early comma |
| `cutInWords` | 2 | the words, heard over xenon's voice and not its own, that cut it off: one is too often a stray sound; a finished line of one word still cuts in |
| `ownWordsPercent` | 70 | speech to text hears xenon's echo with some words wrong, so most of a line's words, not all, make it xenon's own |
| `ownWordsSeconds` | 4 | its echo comes back well within this; words older than this, said back, are the person's |
| `echoTailSeconds` | 0.35 | a room's echo of xenon's voice dies down within this after it stops |
| `draftStartTokens` | 8 | a draft is taken only if llama-server can read it and write this many tokens of the reply within the turn's pause (`turnOverSeconds`): enough to start speaking |
| `draftSliceSeconds` | 0.1 | a draft reads its prompt in slices this long, so a newer read, or the turn, waits at most this |

`talkTo`, talking to another device:

| Setting | Value | Why |
|---|---|---|
| `frameSeconds` | 0.04 | the sound crosses in pieces this long: short enough not to delay hearing, few enough for the link's queue |
| `beatSeconds` | 2 | the listening device says it is still there this often, as a quiet one can't be told from a lost one |
| `silentSeconds` | 6 | nothing from it for this long, three beats, is a device lost |
| `playedSeconds` | 0.1 | how much of its voice was played is told back this often, which it needs to know when you have heard it all |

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
| `loopRatio` | 2.4 | a line whose text compresses more than this, Whisper's test, is Moonshine looping on noise ("the website of the website of …") and is dropped; sherpa-onnx caps a line only at 15 tokens a second, room for dozens of loops, and a line said once compresses under 1.5 |

`wake`, the wake word, xenon-wake on ONNX Runtime:

| Setting | Value | Why |
|---|---|---|
| `threads` | 1 | the models are small: one thread keeps up with a step every 20 ms, at about 1% of a core |
| `model` | `FrozenWolf/xenon-wake`: `thresholds.json`, `frontend.onnx`, `conformer.onnx` | the models' contract, the front end and the checker, which every device runs |
| `detector` | `tcn-l.onnx` | the detector thresholds.json names |
| `lowEndDetector` | `tcn-m.onnx` | under `lowEndGB`, the cheaper one (42 k weights) its `low_end` names |

`owner`, only the owner's voice:

| Setting | Value | Why |
|---|---|---|
| `phrases` | 3 | "Hey xenon" said this many times: each is only about 2 s, so a few |
| `sentences` | 2 | then this many sentences read out, the longer prints the strict ask check needs; one `voice.read_<n>` word each, the line the app shows |
| `readOutSeconds` | 2 | a line read out shorter than this is too little to know a voice by, so it isn't kept |
| `wakeAt` | 0.58 | the wake check, lenient, as 2 s tells voices apart poorly: you fail it about 2% of the time, others pass about 40% (80 LibriSpeech speakers) |
| `askAt` | 0.81 | the ask check on the whole turn, strict: you fail it about 2% of the time, others pass about 2% |
| `checkerScore` | 1.5 | with the check on, the wake checker passes at this, not thresholds.json's 2.25, as the owner check turns other voices away (owner, 2026-11-29) |
| `threads` | 1 | a voiceprint is made once a wake and once a turn: one thread is enough |
| `model` | `csukuangfj/speaker-embedding-models`: `wespeaker_en_voxceleb_resnet34_LM.onnx` | WeSpeaker ResNet34, trained on VoxCeleb, as sherpa-onnx runs it; 27 MB |

`naturalVoice`, Pocket TTS on its own `llama-server`:

| Setting | Value | Why |
|---|---|---|
| `voice` | `alba` | the one voice xenon speaks in, of those its mmproj holds (owner, 2026-11-29: one voice, no picker) |
| `model` | `FrozenWolf/xenon-voices`: `english-q4_k_m.gguf`, then `mmproj-english-voices-q8_0.gguf` | the backbone, Q4, and the mmproj that holds the voices; 106 MB together |

Kept in Go, as contracts: the wake models' shapes (`wake.go`: 20 ms steps, two frames of 40 bands each,
the checker's 198-frame window), with their thresholds in thresholds.json; "Hey xenon" as speech to text
spells it (`wakeWord`); `owner.json`'s format; 24 kHz speech (`SpeechRate`, what Pocket makes and the apps play) and
`voice.sock` (the socket, beside `llama.sock`, in `thinking/local`); a draft's fields (`draft`,
`deadline_ms`, `admit_tokens`, `slice_ms`) and `GET /props`' `draft`, as `speculative-draft.patch` names
them; `spd-say` and PowerShell's System.Speech, the desktops' speech programs. The llama-server's flags, and how
long it may take to load, come from `thinking.local` (`thinking/local/README.md#start`).

---

## Files

| File | Feature | What it does |
|---|---|---|
| `bind/voice.go` | all | The door: the calls, the mic queue, getting ready, starting and stopping Pocket, the wake word and the chat it talks in, whether the mic cancels echo; teaching, `owner.json` and the owner checks |
| `download.go` | Getting ready | The pinned model files, and downloading them |
| `sherpa.go` | Getting ready | sherpa-onnx's C API, opened at run time: voice detection, speech to text, voiceprints |
| `ears.go` | Hearing, wake word, only my voice | 30 s of sound; the wake word, voice detection, speech to text and voiceprints, and listening after a wake |
| `owner.go` | Only my voice | Your voice as taught, teaching it, and the wake and ask checks |
| `wake.go` | Wake word | The two stages |
| `turn.go` | Hearing, cutting in | When the turn is over; stop words; own words, cut-in, what was missed |
| `talk.go` | Talk mode, wake word, only my voice, answering early, cutting in | Ask in the chat, or stop it; only the owner's turns; a wake's talk and its 5 s follow-up; each line read ahead, a pause drafted; cut-in; whether hearing listens over xenon's voice |
| `ahead.go` | Answering early | Read the turn so far into the model on this device; draft the reply |
| `spoken.go` | Speaking | The reply cut into pieces to speak |
| `reply.go` | Speaking, natural voice, cutting in | Speak the reply in the device's own voice, or the natural voice while it is on and ready; hush; what was heard of it, and its echo |
| `speak.go` | Speaking | Pocket's streamed `/tts` |
| `talkto/` | Talking to another device | The sound to the device that hears, its events and voice back, and telling a lost one |
| `config.go` | all | xenon.jsonc's `voice`: the models, how hearing hears, the wake word, the owner's voice, how soon a reply is spoken, the natural voice, cutting in |
| `thinking/request.go` | Answering early | The exact request a turn would send the model on this device, made without sending it |
| `bind/local.go` | Answering early | The model on this device to read into, while it answers this device's chats |
| `internal/desktop/audio.go` | all, desktop | The desktop mic and speaker (malgo) |
| `internal/desktop/listen_windows.go`, `listen_other.go` | Cutting in, desktop | The mic through the system's echo cancelling, where there is one for xenon |
| `internal/echomic` | Cutting in, Windows | The mic through Windows' Voice Capture DSP, from Go over COM |
| `internal/desktop/speak.go`, `speak_other.go`, `speak_windows.go` | Natural voice, desktop | The desktops' own voice: speech-dispatcher, Windows' speech synthesizer |
| `internal/sound` | all | Reading a recording; the apps' float32 samples, both ways |
| `internal/libs` | Getting ready | Where an app ships a shared library |

## Tests

No sound is played: speakers are fakes and mics are files. Cutting in is tested on words and a fake
speaker's `Played`: xenon's own words heard back, the person's two words, what they missed, and when a
mic without echo cancelling listens. On Windows, `internal/echomic` checks the Voice Capture DSP opens
on the default mic and speaker and hands over its sound as fast as it is heard. A wake's talk is tested the same way: its words lose "Hey xenon",
it ends after 5 s of nothing, and a wake phrase over xenon's voice or its echo is dropped. Only my voice
is tested on made-up voiceprints: how alike they are, teaching kept in `owner.json`, the wake refused
until taught, and a turn checked on its sound from its wake phrase. Answering early is tested on a
stand-in llama-server: each line read, the pause drafted as the turn's own request plus its fields, the
newer words read after the ask; and `thinking`'s `Request` is the body the turn then sends. The natural
voice is tested on that stand-in too: the device voice speaks by default and while Pocket gets ready,
Pocket once it is on, and the device voice again once it is off and its `llama-server` has ended. Tests that
need the models skip unless `XENON_VOICE` (the models) and `XENON_VOICE_LIBS` (ONNX Runtime,
sherpa-onnx) are set. With the test sets they also check:
- **Wake against its reference run, score by score** (`XENON_WAKE`, the models' test clips), with both
  detectors, and log the front end and detector's CPU: about 8 ms a second of sound on the Mac.
- **Wake on the phones' raw recordings,** 16 of 20 on the A33 and 19 of 20 on the S26 (`XENON_PLAYS`).
- **No false wake in an hour of speech** (`XENON_LIBRI`, LibriSpeech test-clean), logging the fires and
  the share of a core, about 1%.
- **Only my voice on 80 speakers,** each taught as teaching does, logging how often the owner fails each
  check and others pass it (`XENON_OWNERS`: a folder of 16 kHz `.wav` per speaker, from LibriSpeech
  test-clean and dev-clean).
- **The word error rate and how soon each line is ready** (`XENON_CLIPS`, recorded asks and their
  words). Pocket on a real
llama-server logs its first sound and speed, never played (`go test -tags real -run TestPocket` with
`XENON_LLAMA`, the folder llama-server is in).

- **Talking to another device** with two devices over a fake link: the sound arrives whole in frames, a hush and the end
  cross, a played count from before a hush is dropped, the reply's events and voice reach the phone and not the Mac's own app,
  and an unreachable, busy or lost device says so. `TestTalkToLatency` logs how soon a recording is heard on the Mac and through
  a phone (`XENON_SPEECH`).

On devices, speech goes in as files, so tests stay silent: Android's debug `HearFile` receiver; on a Mac or
iPhone, the link `xenon://hear?talk=true` or `xenon://hear?path=Documents/hello.wav` in Debug and Test builds;
on the Apple Watch, `talk-on`, `talk-off` or a WAV put in the app's Documents in a Debug build;
on Windows and Linux, `Xenon.Desktop talk on` and `Xenon.Desktop hear <full path>` in a Debug build.
