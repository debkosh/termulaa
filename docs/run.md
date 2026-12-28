# A command that needs the person's password

**Date:** 2026-12-28 · **Status:** a trial on branch `run`; not agreed, not released

## What is asked

Sudipta, 2026-12-28, in aanthai's orchestrator session: "The sessions k here
should be able to use termulaa to run those command and ask me to wnter the
password at a terminala crenn just like the browser signin stuff".

## The shape

```
termulaa run 'keykosh unlock' 'To lay out the keys this build needs.'
```

1. Their phone is told, as for a browser sign-in. The notification says why, and
   opens the page. It does not have the command in it.
2. The page, `/run/<id>`, shows which session asks, why, the exact command and its
   folder. Nothing has run. They tap **Run it** or **Not now**.
3. The command runs in a terminal on the page. When it asks for a password, a
   password field opens under it.
4. The agent, which has waited, gets the exit code and what was printed after the
   last thing they typed.

It starts when they say so and not before: they may come hours later, and sudo
gives up on a password after five minutes. It starts only while the agent waits. A
command too long for the screen cannot be started until its end has been shown, and
characters that would hide or turn around a part of it are spelled out.

It runs in the agent's folder and with the agent's environment, so it finds what
the agent would find.

## Where the password goes

- **From the page, in one piece**, from a real password field. Typed key by key
  into the terminal, a phone's keyboard may learn it.
- **Only while the terminal does not print what is typed** (echo is off). termulaa looks at that moment and refuses it otherwise: sent before
  the command asks, or after it ended, a terminal would print it.
- **To the command, and nowhere else.** The run is not among the terminals, so it
  has no scrollback file, no shell history and no entry in `state.json`. What is
  sent is not logged.
- **Not to the agent.** Should the command print it back, it is masked in what the
  agent gets. That is by its exact characters: printed in another form, such as
  base64, it gets through. The output is given once, to the command that waits, and
  then dropped.
- It passes through the server unencrypted in its memory, as all that is typed in
  a terminal or the browser does: TLS ends there.

This keeps it from reaching an agent by accident. It is no wall: agents run as the
person, and one that set out to could ask for a command that keeps the password.
That is why the exact command is shown first. A script it calls is not shown, and
could change after it was read; and a name such as `sudo` is whichever one the
agent's PATH finds.

## The first use needed none of this

It was asked for `keykosh seal`, which asks for no passphrase (2026-12-28: tried on
a scratch kosh, and its README says so). `unlock` and `passwd` do.

## What was looked at

- VS Code (1.121): stops at a password prompt and has the person type in the
  terminal; the secret does not go through the model.
- Cursor's CLI: a masked field, passed to sudo alone.
- Warp: the person takes over the terminal. Its users report that the agent does
  not go on by itself afterwards; here the waiting command returns.
- Two open source terminals, and by their account iTerm2, tell a password prompt as
  here: a line is read with echo off.

## Not there yet

- A program that reads each key itself, as some full-screen ones do, is not seen
  to be asking. The person opens the field, which is a password field there too.
- A browser may offer to save the password, and the app's page may be filled in by
  Android. The field says it is a one-time code, which should stop the first; that
  wants a look by hand in each browser, and the second a change in the app.
- If termulaa restarts or updates meanwhile, the command ends and the agent is told
  that it lost touch. It asks again.
- The page is served by the server, so this needs a new server as well.
- Not tried: a real phone.
