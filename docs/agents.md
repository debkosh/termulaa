# Agents and Terminals

**Date:** 2026-12-16 · **Status:** built, in 0.17.0

## Problem

People could not tell what termulaa is. The phone app had Chats, Calls and
Machines; the website had Machines and Phone. The same thing had two names, and
the website could not show or answer an agent at all.

## The model

termulaa is your coding agents and terminals, from anywhere. It has two places
and a settings page, the same on the website and the phone:

- **Agents**: every agent session on your machines. Those that need you come
  first, then those working, then those that finished. Open one to read it,
  reply, or allow or deny what it asks.
- **Terminals**: your machines, and the terminals open on each.
- **Settings**: phones and other paired devices, notifications, and on the phone
  calls and voice.

A notification is only a ping about something in Agents. It opens that agent.
Calls are a way to answer one, so they have no place of their own.

## Who keeps the list

The machine the agent runs on. The website and the phone read the same list from
it, through the tunnel their terminals use, so they cannot differ. Nothing about
an agent is stored on the server. What is read passes through it unencrypted,
as terminals do; notifications stay sealed to the phone.

Each session is one file, `~/.termulaa/agents/<id>.json` (0600), under a lock
while it changes. Its writers are short processes:

| What happens | Who tells | State |
|---|---|---|
| a prompt is given | hook `UserPromptSubmit` | `working`, and the prompt is a message from `you` |
| it asks for permission | hook `PermissionRequest` | `needs`, with the ask |
| it asks a question in a dialog | hook `Notification`, `elicitation_dialog` | `needs` |
| it stops with a question | hook `Stop` | `needs` |
| it stops | hook `Stop` | `finished`; stays `working` if background work goes on |
| it ends | hook `SessionEnd` | the file goes |
| any program runs `termulaa notify` | that command | `info` is `finished`; `decision` and `blocker` are `needs` |

A permission answered at the computer fires no hook; the result of that very
tool in the transcript says so, which the waiting hook and the list both check.
So does an Escape, which leaves its own line there. A file untouched for 7 days
goes, and so does one whose session is dead. A session keeps its last 50
messages.

The id is the session's, which is also the key of its notifications. `termulaa
notify` run inside a Claude Code session adds to that session; elsewhere its
`-key`, or else its `-from`, is the id, so ids can hold spaces and slashes:
escape them in a URL.

`termulaa notify install` adds the hooks, and brings an older set up to date
without asking again; `GET /api/notify/hooks` says `installed` only for the
current set. The three minutes before a notification goes do not apply to the list, which is
always current.

## The machine's API

Served on loopback with the rest of termulaa, and reached at
`/rc/t/<machine>/api/agents` through the server. Times are unix seconds.

```
GET  /api/agents
     {"agents":[Agent...]}                     newest first
GET  /api/agents/{id}
     Agent with "messages":[Message...]        oldest first
POST /api/agents/{id}/reply    {"text":"..."}  204; types it and enters it
POST /api/agents/{id}/answer   {"ask":"<ask id>","allow":true}
     204; 409 when that ask is over
POST /api/agents/{id}/terminal {}             200 {"tab":"<tab id>"}
     the tab that shows the agent's own terminal, opened if need be;
     404 when the agent is gone, 409 when its terminal is

Agent   {"id","name","agent","folder","state","at","last","level","link","can_reply","ask"}
        agent: "Claude Code", or "" for a program that only notifies
        state: "needs" | "working" | "finished"
        last:  the newest message's title
        can_reply: whether a reply can reach it now ("Without a terminal", below)
        terminal: true when it has a terminal to open; else there is no "Open terminal"
        pane:  the tmux pane or termulaa terminal it runs in; absent without one, and
               for a pane of a tmux server other than the default one ("With a
               terminal", below)
        ask:   absent, or {"id","title","detail"}   detail is the command or file
Message {"id","at","who":"agent"|"you","level","title","body"}
```

- `name` is the session's own title if it has one (`claude --name`, `/rename`),
  and else as `termulaa notify -from` defaults. Claude Code gives its hooks the
  title only with a prompt (`session_title`); a rename after that is read from
  the session's transcript, whose `custom-title` lines are not documented, so
  without them a rename shows from the next prompt on. A name that Claude Code
  made up itself is not a title. Notifications carry the same name; the phone
  knows an agent by its `id`, so a rename does not split it in two.
- An ask is also a message, with the same `id`. Once it is over the agent has no
  `ask`, and that message stays as what was asked.
- A message's `body` is there when there is more to it than `title`. A stopped
  agent's `body` is all it said, the title's sentence included; any other
  message's `body` goes on from its title.
- A prompt that the person did not give is not listed as theirs: background work
  that is done, or a message from another session. The agent works, and what it
  says after is listed. Around pasted text Claude Code puts lines of its own,
  which are left out; a skill arrives as it was typed, `/deploy staging`.
- A reply while an ask stands is a no with a reason: the tool is denied and the
  agent reads the words.
- A dialog that cannot be answered from here leaves `state` at `needs` with no
  `ask` and `can_reply` false, with a terminal too: words typed into a dialog
  would pick one of its choices.
- A reply that came too late is a 409 with the reason as text; 404 means the
  agent is gone.

An ask is answered only while it still stands. Clients always reply and answer
through these two, never by typing into a pane themselves: the machine knows how
to reach its agent.

## With a terminal

The words are typed there. A tmux pane's id, such as `%0`, is unique only within
one tmux server, and a machine can run several (`tmux -L work`). So the machine
keeps the pane together with its server's socket, the first part of `$TMUX`, and
gives both to tmux (`tmux -S <socket>`) whenever it looks for the pane or types
into it. The API and the notifications have no place for the socket, so there
`pane` is given only for the default server, where `POST /api/type` types.

0.17.0 kept the pane alone and asked the default server. Two agents in the first
pane of two servers were then both "%0", and a reply to one was typed into the
other. It was missed because typing into a pane was taken over as it was from
the notifications, which had only ever met the default server; that ids are per
server was written down as how it works, not seen as a fault; and every test ran
one tmux server. `TestReplyFindsItsTmuxServer` runs two with the same pane id.

**Open terminal** asks the machine for the tab (`POST .../terminal`) and opens
`/rc/t/<machine>/tab/<tab>`. Clients never look through the tabs themselves.

- In a termulaa terminal, it is the tab that shows it.
- In tmux, it is a termulaa tab attached to that tmux session, with the agent's
  window and pane selected. Each tmux session has one such tab: while it is open
  it is used again, and only the window and pane change. Two would mirror each
  other, and a grouped session would put a pane in two sessions, so that a script
  asking tmux for `#S` there could be given the wrong name.
- Closing the tab only detaches; the tmux session and the agent go on. Detaching
  in tmux closes the tab.
- A machine on 0.17.0 has neither `terminal` nor the call. Where it gives a
  `pane`, Open terminal leads to the Terminals page, as it did.

## Without a terminal

Many people run Claude Code in the Claude desktop app or an editor, where there
is no terminal to type into. Those sessions run the same hooks from
`~/.claude/settings.json`, so the hooks carry the answers back:

- **Allow or deny**: the `PermissionRequest` hook waits for an answer from here
  and returns it as its decision. The person at the computer can still answer in
  the dialog; whichever comes first counts. This is the same with a terminal and
  without one.
- **A reply to a session that stopped**: a background `Stop` hook
  (`asyncRewake`) waits for it, and wakes the session with the words. With a
  terminal the reply is typed there instead, where it is the person's own
  prompt.
- **A reply while it works**, without a terminal, is kept, and handed over when
  the session next stops, with any others given meanwhile, in order. A prompt at
  the computer does not lose them. If that turn is stopped there with Escape,
  `can_reply` is false until the next prompt, and what was kept waits for the
  next stop.
- **What cannot be answered from here** (a session whose hook has timed out, or
  an agent with no way in) says so: `can_reply` is false, and the page says
  "Answer this one on <machine>", with the `link` when there is one. It never
  offers a box that goes nowhere.

As built, and tested with Claude Code 2.1.348:

- **Nobody is kept waiting.** In the main conversation Claude Code shows its
  dialog at once and runs the hook beside it. Keys typed into the dialog were
  tried first and dropped: its choices vary, Escape stops the whole turn, and a
  key that arrives late goes to whatever is there by then.
- **A subagent's permission is only listed**, not answerable from here: for those
  Claude Code opens its dialog after the hooks are done, so the hook returns at
  once. The same goes for a question with choices (`AskUserQuestion`).
- **Scripts are left alone.** `claude -p` and Agent SDK programs would wait for
  our hooks, so the hooks wait only where `CLAUDE_CODE_SESSION_ATTENDED` is `1`.
  Claude Code sets that and does not document it; without it, sessions are
  listed and cannot be answered from here.
- A waiting hook ends when the ask is over, the session ends, a prompt is given
  at the computer, or after a day.
- The Claude desktop app itself has not been tried, only a program that runs
  Claude Code the way it does.

## The terminal page is the server's

Until now the server passed on the page that the machine's own termulaa serves,
so a terminal opened from the website was a different site inside it. Now the
server serves the terminal page itself, and a machine gives only data: its
`/api/` and its WebSockets (`/ws/`), as in `terminal-protocol.md`.

- The page stays at `/rc/t/<machine>/`, so links and the phone app's WebView
  keep working. Under it, only `api/` and `ws/` go to the machine.
- There is one copy of the page's files, which both the local termulaa and the
  server embed. Opened on the machine itself, termulaa works as it did, without
  a server.
- A machine can no longer put a page of its own on the server's address, so the
  server's content policy covers the terminal too.
- The page has the website's header: Agents, Terminals, Settings, and which
  machine it is. The phone app's WebView, which has a device's session, gets the
  page without it.
- The files are the Go package `src/cmd/termulaa/ui`. What a machine sends back
  under `api/` is marked so that a browser never runs it as a page.

## The server

- `/` is Agents, `/terminals` and `/settings` the others; `/` signed out says
  what termulaa is. `/phone` and `/machines` are gone.
- It remembers a machine's name and when it was last connected, so one that is
  off shows as offline, until its owner forgets it.
- With the page open, the browser can notify when an agent starts to need you.

- `GET /api/machines` is its list of them, the offline ones included. The agents
  are read by the browser, from each machine. One whose termulaa is too old to
  have them says "Update termulaa on <machine>".

## Later

Starting a session from here; notifying a browser with no page open.
