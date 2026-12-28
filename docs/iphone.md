# termulaa on the iPhone: a Home Screen web app

**Date:** 2026-12-28 · **Status:** built, not yet tried on a real iPhone

## What it is

The website, added to the iPhone's Home Screen, that tells you when an agent
needs you. It costs nothing, needs no Apple account, and updates with the server.

A native app through SideStore was looked at first. Apple gives a free account
no push notifications, so it could not do termulaa's main job.

## What you do

1. In Safari, a line above the agents says "Get notified on this iPhone". Show how
   opens the steps in Settings: Share, Add to Home Screen, open it from there.
2. In the Home Screen app, signed in, the same line has Turn on, and the iPhone
   asks. A cross hides the line for good; Settings keeps the way in.
3. When an agent asks, the phone shows its name and the question. Tap it: the
   agent's page opens. Type or dictate, and send.

## What it can't do

- Ring like a call. That needs a native app and the paid Apple account.
- Take an answer on the lock screen: iOS shows no buttons on a web app's
  notifications.
- Take back a question answered elsewhere. It stays on the lock screen until the
  app is next opened, because iOS ends a subscription whose push shows nothing.
- Stay signed in for more than 30 days, as on the website today.

## How a message travels

```
iPhone  --subscription (address and keys)--> server
machine --asks who to tell--> server: phones, and browsers
machine --sealed for the iPhone--> server --signs, forwards--> Apple --> iPhone
```

- **Sealed as now.** The machine encrypts to the key the iPhone's browser made
  (RFC 8291, Go's standard library). Neither the server nor Apple can read it.
- **What is in it:** the agent's name, the question, and where a tap goes. Never
  the details or a command; those are read in the app.
- **The server** signs each push with a key of its own (VAPID), kept in its
  database so that the backup has it. It names its own address as the contact. It
  forwards the message and stores nothing.
- It forwards only to `https://web.push.apple.com`, follows no redirect, and tells
  the machine when Apple refuses. A 404 or 410 from Apple removes the subscription.
- `GET /rc/api/notify` lists these under `browsers`, apart from `phones`, so an
  older machine carries on as it does. Each machine needs the new termulaa before
  it can tell an iPhone.
- The page sends its subscription each time it opens, with its id, so that one
  removed in Settings stays removed. Signing out there removes it. Settings lists it with Remove, and no new address.
- **A newer message** closes the older one of the same agent. Opening the app
  clears the questions that no longer wait. A cancel is not sent to browsers.
- **A tap** opens `/#<machine>/<agent>`, or the message's link when no agent sent
  it, as when a pairing ends, also when the app is open already or was
  signed out.

## The page

- A dialog for the steps, and a page of its own for Turn on, were drawn and
  dropped: each stands between the person and the agents.
- Settings has this iPhone first, with Turn off. Refused, it says where in the
  iPhone's Settings to allow it, as the iPhone asks only once.
- A web manifest, icons and a service worker, and the page kept clear of the
  notch and the home indicator.
- The reply box stays above the keyboard, by `visualViewport` as in the terminal,
  and the bottom bar hides while typing.

## One thing to settle first

A machine with a `notify.env` tells only the one phone set up by hand. That goes
in this order: the Android phone picks "Use my server", the server lists it, a
test message arrives, and then `notify.env` goes.

## To prove on a real iPhone

The simulator is not enough for these:

- the question is hidden on the locked phone when iOS hides previews
- signing in with Google from the Home Screen app comes back to it
- a newer question closes the older one
- several questions in a row, with the app closed and with it open: each appears,
  and stays until it is answered
- the reply box and dictation with the keyboard open
- the browser page and a terminal, inside the Home Screen app

## Checks and release

`resources/scripts/iphone-e2e.sh` runs the pages at an iPhone's size, without Apple.
Try it on the iPhone, then release: the server first, then the machines.
