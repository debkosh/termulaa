# Agents and Terminals

**Date:** 2026-12-16 · **Status:** being built (approved 2026-12-16)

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

A permission answered at the computer fires no hook; its transcript moving on
says so (`wentOn`), which is checked when the list is read. A file untouched for
7 days goes. A session keeps its last 50 messages.

`termulaa notify install` adds the hooks, and brings an older set up to date.
The three minutes before a notification goes do not apply to the list, which is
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

Agent   {"id","name","agent","folder","state","at","last","level","link","can_reply","ask"}
        agent: "Claude Code", or "" for a program that only notifies
        state: "needs" | "working" | "finished"
        last:  the newest message's title
        can_reply: whether a reply can reach it now ("Without a terminal", below)
        pane:  the tmux pane or termulaa terminal it runs in; absent without one, and
               then there is no "Open terminal"
        ask:   absent, or {"id","title","detail"}   detail is the command or file
Message {"id","at","who":"agent"|"you","level","title","body"}
```

An ask is answered only while it still stands. Clients always reply and answer
through these two, never by typing into a pane themselves: the machine knows how
to reach its agent.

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
- **What cannot be answered from here** (a session whose hook has timed out, or
  an agent with no way in) says so: `can_reply` is false, and the page says
  "Answer this one on <machine>", with the `link` when there is one. It never
  offers a box that goes nowhere.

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
  machine it is.

## The server

- `/` is Agents, `/terminals` and `/settings` the others; `/` signed out says
  what termulaa is. `/phone` and `/machines` are gone.
- It remembers a machine's name and when it was last connected, so one that is
  off shows as offline, until its owner forgets it.
- With the page open, the browser can notify when an agent starts to need you.

## Later

Starting a session from here; notifying a browser with no page open.
