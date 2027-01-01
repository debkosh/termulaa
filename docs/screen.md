# A Mac's screen, from the phone

**Date:** 2027-01-01 · **Status:** approved by Sudipta 2027-01-01 ("Go with these", "Yea to all")

A connected Mac with Screen Sharing on has a **Screen** button beside New terminal,
in the app and on the server's page. It shows the Mac's screen and controls it.

## The shape

```
phone or desk ── relay ── JPEG tiles, taps, keys ── termulaa on the Mac ── VNC ──> 127.0.0.1:5900
```

- **macOS does the sharing.** termulaa signs in to the Mac's own Screen Sharing, over
  loopback. It changes no setting, and a Mac with Screen Sharing off has no button.
- **VNC is a library**, `github.com/gen2brain/rfb`: MIT, plain Go, no dependencies of its
  own. Sudipta, 2027-01-01: "We should use some openaource once".
- **The page has no VNC in it.** termulaa reads the picture on the Mac, where that costs
  nothing, and sends the part being looked at as JPEG tiles the size the phone shows.
  noVNC on the phone was tried first, and scrolling was 2.2 pictures a second at
  10 Mbps and 0.4 at 2 Mbps.
- Nothing in the relay's protocol changed: `/screen`, `/api/screen` and `/ws/screen` go
  through it as the terminals do.

## What was decided

Sudipta, 2027-01-01, "Go with these":

- A tap is a click where it lands. Trackpad is a switch in the menu.
- The Android app remembers the Mac's password behind the fingerprint.
- It opens ready to control.
- It is there for any connected Mac with Screen Sharing on.

And "Yea to all": scrolling made quick before the first version, and a Mac that was
unlocked when they connected is left unlocked, with Lock this Mac in the menu.

## Who can connect, and how it ends

- It takes two things: being signed in to the server, as for that Mac's terminals, and
  an account on the Mac. The Mac checks the account, each time.
- The person at the Mac sees macOS's own sign in the menu bar while the screen is
  watched, and its notice when the viewer leaves.
- It ends with Back or Close, or when the phone is silent for 30 seconds. macOS then
  locks the Mac again if it was locked when they connected. termulaa neither changes
  nor works round that.
- After a drop the page says so and offers Connect again. What was open stays open.

## What can see what

- **The password to sign in** is sealed on the page for termulaa on the Mac (a new
  P-256 key each time, AES-GCM), so the server passes on what it cannot read.
  termulaa holds it in memory to sign in. The server does serve the page, so one that
  was taken over could send a page that gives the password away.
- **Everything else**, the pictures, the keys, the clipboard, and a password typed on
  the lock screen, passes through the server as the terminals do: encrypted to it
  and from it, readable in it.
- **Nothing is kept.** No picture, key or password is written to a disk or a log, on the
  Mac or on the server. termulaa logs that a screen was opened, closed, or not opened
  and why.
- **On the phone** the password is encrypted with a key in Android's keystore that needs
  the fingerprint each time it is used. Signing out of the app forgets it.

## How it stays quick

- Changed tiles go at once as rough JPEG, and again sharp when they have been still for
  a quarter of a second. At most three pictures are on the way at a time.
- macOS looks for changes only about every 600 ms while the pointer rests, so after a
  key or a click termulaa moves it one pixel back and forth for 0.8 seconds.

Measured against a macOS 26 virtual machine, through a slowed connection:

| | 40 ms, 10 Mbps | 150 ms, 2 Mbps |
|---|---|---|
| Pictures a second while scrolling | 25 to 30 | 4.3 |
| Times a second the whole scrolling window changes | 9 to 11 | 4.4 |

A key shows in about 90 ms on a fast connection; 45 of 48 were under 200 ms.

## What is not there

- Choosing between displays: a Mac with several shows them as macOS sends them.
- The phone's password keyboard opens on the lock screen only. In another password
  box on the Mac the normal keyboard is up, and may learn what is typed.
- Sound, and files.
- Connecting again by itself after a drop: that would mean keeping the password in the
  page, past the fingerprint.
