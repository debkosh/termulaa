# Session calls: a notification you can talk to

**Date:** 2026-12-01 · **Status:** design, under discussion (not built)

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

He can also start a call: tap a session in the conversation list and call
it (or ops, to ask what everyone is doing). The opening line typed into the
session says he called, and the session answers with where it stands.

## The shape

```
session ──notify──> memd channel ──> phone: rings (a call, by the settings)
                                         │ he answers
phone: speaks the message, listens ──transcribed text──> memd ──> termulaa on the Mac
                                                                 │ types into that session's tmux pane
session: replies in speech ──notify (call key)──> phone speaks it, listens again
```

- **Into the session.** The phone already reaches the Mac's termulaa agent
  through memd (the Machines tab). A new agent call types text into a
  session's pane, as `sessmark` already does for `/rename`. Each notification
  names its session, so a reply goes to the session that rang.
- **On answering**, the first thing typed is a call opening, for example:
  "Sudipta answered by voice. He is listening, not looking. Talk in short
  spoken sentences, say what you will do before anything long, hand long
  work to a background agent, and stay available." On hang-up, a closing line
  returns the session to normal.
- **Back to the phone.** The session answers with `notify`, as now; while a
  call is up the phone speaks it inside the call and listens again.
- **Transcription** on the phone (Android's speech recognizer, offline where
  the language pack is there); nothing leaves the phone but the text, sealed
  as messages are today.

## Still open

- Several sessions ringing at once: one live call, the others waiting (a
  tone and the name; "next" or "later").
- How a call ends: "bye", the button, face down, or a silence timeout.
- Whether the session's in-call replies need anything beyond `notify` (a
  call key, or no length limit).
