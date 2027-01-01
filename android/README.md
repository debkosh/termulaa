# Termulaa for Android

Your coding agents and terminals, from anywhere.

The phone app of a termulaa server (default: `https://termulaa.debkosh.com`).
It shows the agents on all your computers, tells you when one needs you, lets
you answer by text or by voice, and opens the terminals they run in.

*(Screenshots later — the app is a dark terminal-styled UI: Connect, then
a home screen with Agents, Terminals and Settings.)*

## What it does

- **Agents** — every agent on every connected machine, those that need
  you first. An agent's page offers the answer it asks for (a reply box and a
  call, or its link) and the terminal it runs in. What was read last is kept, so
  a machine that is off still shows its agents, dimmed. Design: [docs/agents.md](../docs/agents.md).
- **Terminals** — each machine with the terminals open on it, *New terminal*,
  and how to add a machine. One that is off shows when it was last seen.
  Amber *new output* when a terminal printed something you haven't looked at.
- **The agents' browser** — when an agent asks you to sign in somewhere, a tap
  on its notification, or the button on its page, opens that computer's browser
  in the app; a machine that has one also lists it in Terminals.
  [docs/browser.md](../docs/browser.md).
- **A Mac's screen** — *Screen* on a connected Mac that has Screen Sharing on shows
  it and controls it; the Mac's password is kept behind the fingerprint.
  [docs/screen.md](../docs/screen.md).
- **Watching terminals** — a periodic background check (15/30/60 min, WorkManager)
  and an optional 45-second live-watch foreground service. One notification
  per machine for new session output; separate channel for offline alerts.
  Tapping one deep-links straight into that machine's terminal.
- **Notifications from agents** — `termulaa notify` on any computer reaches the
  phone: one channel per level (finished, needs your decision, blocked),
  spoken into earphones, encrypted to a key only the phone holds. A tap opens
  the agent. Turn it on in Settings > Notifications. Design and
  tests: [docs/notify.md](../docs/notify.md).
- **Session calls** — a notification can ring as a call; you talk, the
  session answers in speech. Settings > Calls picks who hears you:
  Android online or on device, Whisper on the phone (a 160 MB model, fetched
  when chosen), Whisper on the session's Mac (`termulaa speech setup` there),
  or Google Cloud with your API key. [docs/call.md](../docs/call.md).
- **This phone as a machine** — Settings > This phone pairs the phone with a
  dashboard "Pair a computer" code; it then shows up in `termulaa machines` and
  sessions can `termulaa exec` on it, e.g. to reach devices on the home
  network. Runs the APK's own termulaa binary on a socket other apps cannot
  reach, holds wake and Wi-Fi locks, starts at boot.
  [docs/phone-agent.md](../docs/phone-agent.md).
- **Updates itself** — checks the latest release's `releases-android.json`
  (amarit) and offers each new version in amarit's sheet, with that release's
  `android/notes/v<version>.txt` as its notes; Settings > App says whether
  this phone is up to date and checks on demand.
- **Terminal** — the full termulaa web UI (tabs, split panes, key bar) in a
  locked-down WebView sharing the memd session cookie. The app adds nothing
  inside the page.
- **Pairing-code sign-in** — the primary way in. Open the termulaa section of
  your memd dashboard, tap *Pair the app*, and type (or tap) the short code
  into the Connect screen. This works for **every** account type, including
  Google/SSO sign-in, because the code is minted by your already-signed-in
  dashboard. The code is single-use and expires after 5 minutes; case, dashes
  and spaces don't matter. The dashboard also renders the code as a
  `termulaa://pair?...` link — tapping it on the phone prefills and pairs in
  one step (if the link is for a *different* server than the one you're
  signed in to, the app prefills the form but waits for you to confirm the
  switch, since pairing replaces the old sign-in).
- **Transparent re-auth** — redeeming a code gives the app a long-lived,
  revocable app token. The `memd_session` cookie expires roughly daily; the
  app silently exchanges the token for a fresh cookie and retries once,
  automatically. The token and cookie live in EncryptedSharedPreferences;
  everything else in DataStore.
- **Revocation from the dashboard** — every paired phone appears in the
  dashboard's *Paired phones* list (label, paired date, last used) with a
  revoke button. Revoking un-pairs that phone remotely: its next re-auth
  fails and the app drops to the Connect screen with a plain "this phone was
  un-paired" notice. Signing out in the app also revokes its own token
  (best-effort), so the list stays honest.
- **Password sign-in** (secondary, collapsed behind *Sign in with password
  instead*) — for servers with local username/password accounts only; OIDC
  accounts have no password, use pairing. This is the old v1.0 behavior:
  stored credentials, automatic re-login on cookie expiry.

Plain-`http://` servers are unsupported in v1 — the URL field requires
`https`, except literal IPs / `localhost` for development (and the network
security config only actually permits cleartext to loopback and the emulator
host alias `10.0.2.2`).

## Build

Requirements: JDK 17+, an Android SDK with platform 35, and the NDK, because
the APK carries the termulaa binary built by `build/build.sh` (run it first).

```sh
build/build.sh
cd android
ANDROID_HOME=/path/to/android-sdk ./gradlew :app:assembleRelease
ANDROID_HOME=/path/to/android-sdk ./sign-release.sh
# → app/build/outputs/apk/release/app-release.apk

# tests (JVM + Robolectric) and lint, run against the release variant:
ANDROID_HOME=... ./gradlew :app:testReleaseUnitTest :app:lintRelease
```

Before a release that touches the page inside the app, run
`PageAboveSystemBarsTest` on an emulator with Android 15 or later. Older Android
keeps the app clear of the navigation buttons by itself, so it cannot show the
page ending up under them:

```sh
ANDROID_HOME=... ./gradlew :app:connectedDebugAndroidTest \
  -Pandroid.testInstrumentationRunnerArguments.class=com.debkosh.termulaa.ui.PageAboveSystemBarsTest
```

## Signing

Releases are signed with a private key. It lives in the maintainer's key folder
(`$KEYKOSH_ROOT/termulaa/android-release.p12`, password in `android-release.env`
beside it; without `KEYKOSH_ROOT`, `.keys/` at the repo root) and in the repo
secrets `TERMULAA_ANDROID_KEY_B64` and `TERMULAA_ANDROID_KEY_PASS` for CI.
`sign-release.sh` signs the APK Gradle leaves unsigned. A build of your own
installs over a release only after you uninstall the release.

Releases up to 0.13.0 were signed with `signing/sideload.jks`, a key committed
here with its passwords, so anyone could sign as termulaa. It stays only to
sign `signing/lineage`, Android's proof that the private key replaces it: a
phone with an old release takes the next one as an update and keeps its
pairing, and after that refuses any APK signed with the old key alone. The
lineage lets the old key carry the app's data across and nothing else: no
permissions, no rollback. So 0.13.0 and older can't update to a release signed
with it (`INSTALL_FAILED_DUPLICATE_PERMISSION`): install any of 0.14.0 to
0.17.1 first, or uninstall. Android 8, which predates rotation, still sees the
old key. Apps that trust termulaa by its certificate (other
apps sharing their logs, [docs/phone-agent.md](../docs/phone-agent.md)) name
the private key's SHA-256,
`26e451d29eed939d0855891860a16745612d627d3e6be9cac71e8fbf4e02a0bc`.
