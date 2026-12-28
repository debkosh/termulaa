# Agents and Terminals

**Date:** 2026-12-16 · **Status:** built in 0.17, made simpler in 0.18

## The model

termulaa is your coding agents and terminals, from anywhere. It has two places
and a settings page, the same on the website and the phone:

- **Agents**: whoever has something to tell you. Those waiting for you come
  first.
- **Terminals**: your machines, and the terminals open on each.
- **Settings**: phones and other paired devices, notifications, calls and voice.

A notification is a ping about something in Agents, and opens it. A call is a
way to answer one.

## An agent is whoever uses `termulaa notify`

termulaa knows nothing of any one coding agent. An agent, or any script, tells
you something and says how it wants your answer:

```
termulaa notify decision "Tea or coffee?" -reply wait
```

| `-reply` | Your answer | For |
|---|---|---|
| `wait` | the command waits for it and prints it | any agent that can run a command, with a terminal or without |
| `terminal` | is typed into the agent's terminal, and entered | an agent in tmux or a termulaa terminal |
| `link` | you open the message's `-link` and answer there | a session with a page of its own |
| `none` | there is none | an update |

Without `-reply` it is `terminal` where there is one, else `link` if there is
one, else `none`.

`termulaa mcp` is the same as an MCP server, with one tool, `notify`, for agents
that speak MCP: they find it by themselves. Its `instructions` say when to use
it: Claude Code shows a tool's description only once the tool is looked for, and
without them asked in a dialog that nobody saw (tested 2026-12-16). While a call
waits it sends progress each minute, if the agent gave a token, as Claude Code
ends a call that is silent for half an hour.

**Why these two, and no more.** In 0.17 termulaa followed Claude Code by its
hooks, its session files and an undocumented setting, to show what a session is
doing and to answer its permission dialogs. Every other agent would have needed
the same again, and each new version could break it. So what is here now is only
what termulaa itself offers. Tested on 2026-12-16 with Claude Code 2.1.348: a
reply to a waiting command or tool wakes the session minutes later. A message
pushed over MCP into a session at work was not followed, as it did not look like
the person's; words typed into its terminal were. So answers go through `wait`,
and what you say unasked is typed.

### `wait`

- The question goes to your phones and the website. The command holds on until
  it is answered, prints the answer on stdout and ends with 0. It has no time
  limit of its own: the agent ends it by stopping the command.
- When the command is gone unanswered, the message says the agent stopped
  waiting, and there is no reply box. A newer question with the same key takes
  the older one's place, and the older command ends with an error saying so.
- What you say after the answer, as in a call, is kept, and given at once to the
  next `wait` with that key. An agent that stopped waiting unanswered keeps
  nothing: a reply is refused.
- Any other message with the same key while a question stands leaves it
  standing: the agent still wants the answer, and a reply goes to it.
- `notify -cancel <key>` and taking the agent off the list end the command too,
  with an error that says so.
- An answered question is taken back from every phone's notifications.
- It needs a machine that is paired with a server, as the answer comes through
  it, and says so otherwise. With no phone to tell it still waits: the website
  can answer.

### `terminal`

Typed blind, as one line and then Enter, as if at the keyboard. termulaa does not
read the screen: a menu that is open would take the words as a choice, and an
agent that has ended leaves a shell that would run them. Use `wait` to ask.

### Claude Code's own questions

`termulaa notify install` adds hooks that tell you when a session stops or asks
for permission and nobody answers at the computer in three minutes
(`docs/notify.md`). They use only what Claude Code documents for hooks. A
permission is not answered from here: its message has Open terminal, or the
link, and no reply box, as typed words would pick one of the dialog's choices.

## Who keeps the list

The machine the agent runs on. The website and the phone read the same list from
it, through the tunnel their terminals use. Nothing about an agent is stored on
the server. What is read passes through it unencrypted, as terminals do;
notifications stay sealed to the phone.

Each sender is one file, `~/.termulaa/agents/<id>.json` (0600), under a lock
while it changes, by its key: `-key`, else the session Claude Code says it is,
else the name. It keeps its last 50 messages and goes after 7 days untouched.

## The machine's API

Served on loopback, and reached at `/rc/t/<machine>/api/agents` through the
server. Times are unix seconds.

```
GET  /api/agents                {"agents":[Agent...]}          newest first
GET  /api/agents/{id}           Agent with "messages":[...]    oldest first
POST /api/agents/{id}/reply     {"text":"..."}
       204 given or typed; 202 kept for when it asks again;
       409 with the reason as text; 404 the agent is gone
POST /api/agents/{id}/terminal  {}   200 {"tab":"<tab id>"}; 409, 404 as above
DELETE /api/agents/{id}         204; takes it off the list

Agent   {"id","name","folder","state","at","last","level","link","reply","can_reply","terminal","pane"}
        state: "needs" (a decision or blocker nobody has answered) | "finished"
        reply: "wait" | "terminal" | "link" | "none", as the newest message said,
               but "wait" for as long as a question stands
        can_reply: whether a reply can reach it now: for "wait" while the command
               waits, for "terminal" while the terminal is there, else false. "wait",
               "needs" and not can_reply: it stopped waiting
        terminal: whether Open terminal has something to open
        pane: its tmux pane on the default server, or termulaa terminal, else absent
Message {"id","at","who":"agent"|"you","level","title","body","command"}
        command: one for you to run, shown with a Copy button; absent without one
```

0.17 phones and websites read this too: `agent`, `ask` and the state `working`
are no longer sent. A 0.17 machine sends no `reply`: there is a reply box where
it says `can_reply`.

## Open terminal

For a termulaa terminal, the tab that shows it. For tmux, a tab with a tmux
client in it, with the agent's window and pane selected: one tab for each tmux
session, as two would mirror each other. Closing the tab only detaches, and when
the client ends the tab goes. A tmux pane's id means something only together with
its server's socket, which is kept with the agent.

## The terminal page is the server's

The server serves the terminal page itself, and a machine gives only data: its
`/api/` and its WebSockets (`/ws/`), as in `terminal-protocol.md`.

- The page stays at `/rc/t/<machine>/`. Under it, only `api/` and `ws/` go to the
  machine, and what it sends back is marked so that a browser never runs it as a
  page.
- There is one copy of the page's files, the Go package `src/cmd/termulaa/ui`,
  which both the local termulaa and the server embed.
- The page has the website's header. The phone app's WebView, which has a
  device's session, gets it without.

## The server

- `/` is Agents, `/terminals` and `/settings` the others; `/` signed out says
  what termulaa is.
- It remembers a machine's name and when it was last connected, so one that is
  off shows as offline, until its owner forgets it.
- With the page open, the browser can notify when an agent starts to need you.
- Un-pairing a phone closes the terminals open on it.
