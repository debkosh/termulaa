# Session calls: a notification you can talk to

**Date:** 2026-12-01 · **Status:** built in 0.9.0 (incoming and outgoing calls, chats with replies); selectable recognition in 0.10.0; call waiting is next

## Problem

A session's notification is spoken into Sudipta's earphones, but he can only
answer at a screen. He wants to answer by voice: the notification rings
like a phone call, he picks up, hears the message, talks back, and the
session carries on the conversation while he is away from the screen.

## Decisions so far (2026-12-01, with Sudipta)

- **Real calls.** It rings as an Android incoming call (full-screen answer
  and decline, lock screen, the earphone button answers and hangs up).
- **Calls follow his availability** (below), off by default. Under it, each
  level (info, decision, blocker) chooses on its own whether it becomes a
  call or stays an ordinary notification.
- **When it rings** is an option: only with earphones in (else it is the
  ordinary notification), or always.
- **Android's rules stand:** Do Not Disturb and a real call in progress stop
  it; a missed call becomes the ordinary notification.
- **No answer means the session just waits**, as it does today. Nothing
  rings again.
- **Sessions know only notifications.** They never ask for a call and do
  not know one exists until he answers.
- **Open mic, no push-to-talk.** While the call is up the phone listens; a
  pause ends what he said. Call audio mode, so the echo is cancelled.
- **Send at once; the app says what is happening.** His words go to the
  session straight away. The app itself says what is going on ("sent",
  "working"), behind a setting. The session does not repeat back what he
  said; that is extra work.
- **In a call, the session never runs anything longer than about a
  minute.** Longer work goes to a background agent, and the session says so
  ("I've asked an agent to research this"), then stays in the conversation.
  He continues, or says bye.

## The model: a developer on his team calling him

- **Ringing** shows the session's name and project. He answers or declines;
  a missed call leaves a voicemail, which is the notification, and the
  session waits.
- **Short work** (under a minute): the session puts him on hold, checks,
  and comes back.
- **Long work**: a background agent does it, and the session says so. When
  it finishes, the session sends a notification as always; his ring settings
  decide whether that rings as a call. Sessions only ever notify.
- **Ending**: either side says bye. After a long silence, "are you still
  there?", then hang up.
- **A second caller** while he is on a call: a beep and its name (call
  waiting); he switches or lets it go to voicemail.
- **Call log**: each call shows in that session's conversation, with the
  transcript.

## Availability, not call requests

His developers do not know whether he can take a call; they just ping him.
His phone knows. The app has an availability status, like a chat status:

- **Not available**: everything stays a notification.
- **Available, ring**: the levels he chose ring as calls; he picks up.
- **Available, connect**: the levels he chose connect by themselves.

"Only with earphones in" still applies on top: without them it is a
notification.

## Calling a session

He can also start a call: open a session under Agents and call it (or ops,
to ask what everyone is doing). The opening line sent to the session says he
called, and the session answers with where it stands.

## The shape

```
session ──notify──> memd channel ──> phone: rings (a call, by the settings)
                                         │ he answers
phone: speaks the message, listens ──transcribed text──> memd ──> termulaa on the Mac
                                                                 │ types into that session's tmux pane
session: replies in speech ──notify (call key)──> phone speaks it, listens again
```

- **Into the session.** The phone already reaches the Mac's termulaa agent
  through memd (the Terminals tab). A new agent call types text into a
  session's pane, as `sessmark` already does for `/rename`. Each notification
  names its session, so a reply goes to the session that rang.
- **On answering**, the first thing typed is a call opening, for example:
  "Sudipta answered by voice. He is listening, not looking. Talk in short
  spoken sentences, say what you will do before anything long, hand long
  work to a background agent, and stay available." On hang-up, a closing line
  returns the session to normal.
- **Back to the phone.** The session answers with `notify`, as now; while a
  call is up the phone speaks it inside the call and listens again.
- **Transcription** is his choice (0.10.0, "Recognition" below): Android's
  recognizer online or on device, Whisper on the phone, Whisper on the Mac,
  or Google Cloud.

## As built (0.9.0)

- **Wire.** `termulaa notify` adds `machine` (the agent's label on the
  rendezvous) to each message, and `pane` (`$TMUX_PANE`, or
  `$TERMULAA_SESSION`, the session's id, in a termulaa tab) to one whose answer
  is typed there; a pane of another tmux server than
  the default one is left out, as its id would name a stranger's. `key` is the
  agent's id on that machine. A message without a machine cannot be answered,
  so it never rings and has no reply box.
- **Answering goes through the agent's machine** ([agents.md](agents.md)):
  everything he says, `[phone]` and `[voice]` and the `[call]` lines, is
  `POST api/agents/{key}/reply` there, and the machine knows how to reach it.
  So an agent without a terminal rings and is answered like any other. It
  rings only when the machine says it `can_reply`. `api/type`, below, is only
  for a machine whose termulaa is older and keeps no list of agents.
- **One that waits** (`notify -reply wait`) would take the first thing it is told
  for the answer. So neither `[call]` line is sent to it: his first sentence is
  the answer, marked `[voice]`. What he says after that is kept on the machine,
  and the app says "It hears that when it asks again". The agent's next question
  is said in the same call.
- **Agent.** `POST /api/type {"pane":"%12","text":"..."}` types one line into
  that pane of the default tmux server, or the termulaa session with that id, and presses Enter (`src/cmd/termulaa/typein.go`). The phone
  reaches it through memd like the terminal API (`MemdClient.typeInto`),
  finding the machine by label among the connected agents (`call/Replier.kt`).
- **Phone.** `call/Calls.kt` is the call: `Inbox` offers each message to it
  first; it rings through a self-managed Telecom account
  (`CallConnectionService`), a CallStyle notification with a full-screen
  screen (`CallActivity`), insistent ringtone, 30 seconds, then a missed call
  and the ordinary notification. "Connect" answers at once and opens the call
  screen (over other apps when that permission is given). In the call,
  `CallVoice` speaks with call audio and listens with Android's recognizer,
  never both at once. Who listens is the Recognition setting (0.10.0,
  below); the pause that ends a sentence is a setting, 1.5 to 4 seconds,
  2.5 by default.
  `CallService` holds the microphone in the background.
- **Lines typed into a session in a terminal:** `[call] <name> answered your
  notification by phone. ...` or `[call] <name> is calling you ...`, then
  `[voice] <their words>`, then `[call ended] <name> hung up; ...`. A typed
  reply from the agent's page is `[phone] <text>`. The name is the account's. The opening
  line carries the rules (`call/CallText.kt`), so a session needs no
  instructions of its own; it may have them, and they win on how to notify.
- **Two voices (0.9.2).** The session speaks in his chosen voice; the app's
  own lines in another voice of the same language (else a higher pitch).
  After each sentence the app reads back what it sent ("Sent: …"), a
  setting on by default, so a mishearing is heard at once.
- **Ending.** "Bye", "bye-bye", "goodbye", "hang up", "that's all" (punctuation
  and dashes ignored); the button; the
  earphone button (Telecom). Two minutes of silence from both sides: "Are
  you still there?", then 30 seconds and it hangs up.
- **One call at a time.** Another session's message during a call stays a
  notification, unspoken.
- **In the app**, an agent's page has Call, and shows the calls made and missed
  between its messages. Settings > Calls has availability, which levels ring
  and earphones only.

## Recognition (0.10.0)

Settings > Calls has Recognition: five engines, the pause, and "Test
recognition". The choice is `PushStore.recognition` (before 0.10 the
online/offline switch; its "offline" carries over as on device).

| Engine | How | Where the voice goes |
|---|---|---|
| Android online | `SpeechRecognizer`, prefer offline false (the 0.9.1 default) | Google |
| Android on device | `SpeechRecognizer.createOnDeviceSpeechRecognizer` on API 31+ when available, else prefer offline | nowhere |
| Whisper on the phone | sherpa-onnx (`com.github.k2-fsa.sherpa-onnx:sherpa-onnx` v2.0.2 from JitPack), Whisper **base** multilingual int8 (sherpa-onnx's export on Hugging Face, `csukuangfj/sherpa-onnx-whisper-base`, 160 MB, sha256-checked), downloaded to the app's files when chosen, with a progress line. Language `en`. It takes no prompt, so the word list does not reach it. Loaded on the first sentence of a call, freed when the call ends | nowhere |
| Whisper on the Mac | `POST /api/transcribe` on the session's machine (`Address.machine`) through memd, like `/api/type` | his machine |
| Google Cloud | v1 `speech:recognize` with his API key (header `x-goog-api-key`), model `latest_short`, `en-IN` with `hi-IN` as the alternative, the phone's word list as phrase hints (boost 10), automatic punctuation | Google |

- **The three recording engines** share one front end (`speech/Ear.kt`,
  `RecordingEar`): `AudioRecord` at 16 kHz mono from the
  `VOICE_COMMUNICATION` source (in a call Android routes it to the call's
  microphone, earphones included; 0.10.3 to 0.14.1 used `VOICE_RECOGNITION`,
  which worked in the test but gave calls on his phone empty, early-cut
  sentences), 32 ms frames, the Silero voice model
  (`VoiceDetector`, `assets/silero_vad.onnx`, 640 KB, run by sherpa-onnx;
  since 0.14.1: loudness took his room at -25 dB for speech, so a sentence
  never ended) deciding speech or not for each, and `Endpointer`: a sentence starts at the
  first speech frame with 300 ms from before it, and ends after the pause
  setting of no speech, keeping 300 ms of tail; under 250 ms of speech is
  dropped (a cough), 30 s is the cap. Sentences are transcribed one at a
  time, in order, while the mic stays open.
- **A microphone that stops by itself is opened again** (0.10.1): when the
  recorder will not start, cannot be opened, or a read fails (the audio
  route changed, another app took it), it reopens after 300 ms; after three
  failures in a row with no speech heard, the app says once why, in its own
  voice, and keeps retrying every 2 s. A missing microphone permission is
  said too. Before 0.10.1 such a stop was silent and final: the call never
  heard him again.
- **Turn-taking is unchanged:** the ear is paused before the phone speaks
  and opened after; a sentence he was halfway through when the phone had to
  speak is still sent (it is flushed, not dropped).
- **Not ready means Android online.** Whisper on the phone before its model
  is there, or Google without a key: the call uses Android online and the
  app says so in its own voice. A sentence an engine could not transcribe is
  said as "Not heard: <why>" (the Mac's "downloading its speech model, 40
  percent", Google's error message).
- **Test recognition** hears one sentence. With an Android engine chosen it
  shows what that engine heard; otherwise it records the sentence once and
  shows what each recording engine made of it and how long it took (Whisper
  on the Mac uses the machine of the most recent session that can be called).
- **The Google key** lives only in the encrypted `PushStore`; the screen
  shows "API key saved" and a Remove button, never the key. Model choice:
  `latest_short` is v1's model for short directed speech and works with an
  API key on the synchronous call. Not verified against Google yet (no key on
  this Mac): whether `latest_short` accepts `alternativeLanguageCodes`; if
  Google refuses it, the test shows Google's message.
- **The words** for Google are a list on the phone (defaults: termulaa, memd,
  project-b, orchestrator, keykosh, synckosh, amarit, haan, theek hai, kal
  subah and others), edited on the card.

**On the Mac** (`src/cmd/termulaa/speech.go`): `POST /api/transcribe` takes a
WAV body (8 MB at most) and answers `{"text":"..."}`. It runs whisper.cpp's
`whisper-cli` (found on PATH, `/opt/homebrew/bin`, `/usr/local/bin` or
`~/.local/bin`) with `ggml-large-v3-turbo-q8_0.bin` from
`~/.termulaa/models/`, language `en`, and `--prompt` built from
`~/.termulaa/vocabulary.txt` (one word or phrase per line, `#` comments,
written with the defaults on first use, read on every request so edits apply
at once). One transcription at a time. Without the model, the first request
starts its download (874 MB, sha256-checked) and answers 503 "the Mac is
downloading its speech model, N percent" until it is there; `termulaa speech
setup` does the same up front, and `termulaa speech transcribe <file.wav>`
runs one file as a call would. Install whisper.cpp with `brew install
whisper-cpp`; on Sudipta's Mac it is built from source (my-claude-setup
`tools/install.sh whisper-cpp`). Measured on the M3 Ultra: about 0.6 s per
sentence through the endpoint, warm.

## Next

- Call waiting: a beep and the name; "hold on" switches, or it goes to
  voicemail.

## Later (ideas from Sudipta, 2026-12-01, not designed yet)

- **Screen sharing as a picture.** In a call, "look at this" (or a button)
  takes one screenshot of the phone's screen and sends it to the session:
  the agent saves it beside the session and types `[screenshot] <path>`.
  No video. The other way too: a session can send a picture into the chat.
- **An AI team.** Each repo is a team with one manager session that can
  start new employee sessions. Every session is a contact who can ping him
  directly, as orchestrator and workers do today. He manages a team through
  its manager, or talks to any developer directly. The app's contacts would
  group by team, with the manager first.
