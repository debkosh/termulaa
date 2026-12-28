# A browser the agents share

**Date:** 2026-12-22 · **Status:** approved by Sudipta 2026-12-22 ("Yes proceed and release")

## What is asked

Sudipta, 2026-12-22: "I would like our sessions to be able to use a stable
persistance browser profile either in playwrith or a chrome or aomething and i
should be able to see whats hapeening on that browser via termulaa and also
control that for logins and stuff", and "this way we can may be create and
explore internal office portals and byild agents or connectors in aanthai
quickly".

On whether sessions share one profile, Sudipta, 2026-12-22: "Sessiona can share
profile create a new one if they want...  Also they can see all the existing
profile so that they can use an existing one".

## The shape

```
agent ── Playwright, DevTools protocol ──> termulaa ── a pipe ──> Chrome, one for each profile
phone or desk ── relay ── pictures, taps ──────┘
```

A profile is a folder in `~/.termulaa/browser`, and a Chrome of its own. termulaa
starts it when it is first used, keeps it running, and is the only one who speaks
to it, over a pipe: there is no debugging port.

- **Agents** connect with Playwright to the address `termulaa browser connect`
  prints, so they have all of it, the network traffic too. An agent is shown its
  own tabs and the windows those open, not another agent's, and finds them again
  when it connects again. It cannot close the browser.
- **Profiles** are for any agent to use. One named `shared` is always there, and is
  what an agent has unless it says `-profile <name>`. `termulaa browser profiles`
  lists them all: what each is for, and the sites where the person was asked to sign
  in and gave the page back.
  `termulaa browser create <name> <what it is for>` makes one, for a second
  account on a site, say. A name nobody made is refused, so that a slip does not
  open an empty one. To remove one, stop termulaa and delete its folder.
- **Sign-ins** belong to the profile: signed in once, every agent that uses it is. They
  outlive a restart, session cookies too. Tabs do not.
- **`termulaa browser login <url> <why>`** tells the person's phone, puts the
  page in front of them with what to do there above it, and waits until they have
  taken control of it and given it back. The agent then looks whether it is done.
  There is no other button. Sudipta, 2026-12-28: "just a browser opens and i can
  take control and release and the agents instruction on what needs to be done".
- **The page**, `/browser`, on the machine and on the server at
  `/rc/t/<machine>/browser`: the tabs of every profile and whose they are, the one
  shown as pictures, and Take control.

## While the person has a tab

- What its agent sends to it waits, and is done in order once it is given back.
  Its other tabs, and other agents, go on.
- Its agent is told where the tab goes and nothing else: no requests, no console,
  no dialogs. So a password is not in what an agent records of the traffic.
- A window the tab opens is theirs as well, from its first moment.
- The tab stays theirs for five minutes with the page closed, since a phone drops
  the page when they look up a code in another app; and for as long as an agent's
  question about it is open.
- What they type is not logged.

## Who can reach it

- Over the server: who can open the machine's terminals, which is the person.
- On the machine: any program that can reach termulaa's port, which can open a
  terminal already.
- Agents are kept apart so that they do not disturb each other. That is no wall:
  they run as the person, and one that set out to could read the profile's files.
- A profile keeps accounts apart, not agents: any agent can use any of them.
- A profile's folder is 0700, and its cookies are encrypted with a key Chrome
  has built in, not the keychain's: that one is locked to what runs in the
  background, and Chrome then keeps no cookie at all (measured).

## What was tried

- Chrome with its windows open behind others on a Mac: drawn late or not at all.
  Without a window: 11 to 19 ms from key to picture, most of the time.
- Pictures at twice the density: Chrome sends them at the page's own size
  whatever the setting, so text is soft when zoomed.
- Holding back everything an agent sends to a held tab left new windows blank:
  they wait for the agent's word to load. That one passes.

He tried the trial from his phone on 2026-12-22, signed in to Zoho, and the agent
went on: "Tried the demo nice". The sign-in outlived a restart.

## Not there yet

In its first seconds Chrome now and then takes a while to give a first picture:
mostly under a second, 2.4 s at worst when timed, and once over 8 s in the checks.
It comes by itself. Why is not known. Asking for a screenshot instead of waiting
did not help (2026-12-23).

When the Mac runs out of memory, macOS suspends apps, Chrome among them, and leaves
those without a window suspended for good (seen 2026-12-25: two browsers took
connections and answered nothing, and their page processes, unable to reach the
main one, used four cores for hours). Each message to Chrome now goes with a
SIGCONT, which wakes it. One that nobody uses stays suspended until then.

An extension that a company's policy puts in every profile acts here too.
CrowdStrike's reloads the front tab when Chrome starts, and that was an agent's
first: one cold start in four broke off its first page (2026-12-26, `ERR_ABORTED`,
or "interrupted by another navigation to about:blank"). termulaa now keeps a tab of
its own in front, which nobody is shown, and that one gets the reload.

File pickers, HTTP sign-in prompts, passkeys and security keys (they would be the
Mac's, not the phone's), sound, copying from the page to the phone, a list inside
a frame of another site. Google may refuse a browser that says it is automated,
and this one does say so.
