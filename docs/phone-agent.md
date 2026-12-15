# The phone as a termulaa machine

The termulaa Android app can make the phone a machine like any other: it
shows up in `termulaa machines`, and a session can run
`termulaa exec <phone> -- '<cmd>'` there, typically to reach devices on the
home network.

## How it works

- **One binary.** The APK carries the ordinary termulaa binary, built by
  `build/build.sh` for `android/arm64`, as `lib/arm64-v8a/libtermulaa.so`
  (`android/app/build.gradle.kts`, task `agentBinary`). Android extracts it to
  `nativeLibraryDir`, the one place an app targeting API 29+ may execute files
  from. That path changes with every update, so it is looked up at each start.
  The binary never updates itself here; it updates with the APK.
- **A cgo build.** Android has no `/etc/resolv.conf`, so a `CGO_ENABLED=0`
  binary cannot look up names (`lookup … on [::1]:53: connection refused`). The
  android target is linked by the NDK's clang and asks the system resolver,
  which also honours Private DNS and VPNs. Segments are 16 KB aligned for
  16 KB-page phones.
- **A private socket, not loopback.** On a computer 127.0.0.1 belongs to one
  user; on Android every app can connect to it, and a shell reached that way
  would run as termulaa with its microphone permission. So the app starts the
  server with `-socket <filesDir>/t.sock` and the agent with
  `-rc-target <same path>`. Other apps cannot reach a file in app-private
  storage. The Host check still uses the configured port, because the
  rendezvous rewrites Host to `127.0.0.1:<port>`.
- **Pairing.** Settings > This phone takes the code from the server's "Add a machine"
  and a machine name; the app runs the binary once with
  `-rc-save -rc-code … -rc-label …`, so the token lands in
  `<filesDir>/home/.termulaa/rc.json`. The server mints codes only for a browser
  session, so the app cannot mint its own.
- **Staying up** (`agent/AgentService.kt`), following what termux-wake-lock
  does: a `specialUse` foreground service (it may start at boot and is not cut
  off after 6 hours, unlike `dataSync`) runs the server and the agent and
  restarts either with backoff; holds a partial wake lock and a
  `WIFI_MODE_FULL_HIGH_PERF` Wi-Fi lock; asks for the battery-optimisation
  exemption when switched on; starts at boot and after an update
  (`AgentBootReceiver`); and `AgentWorker` restarts it every 15 minutes if it is
  wanted and gone. The notification has a Stop action.
- **The shell.** Commands run as the app's user under `/system/bin/sh -lc`
  with `HOME=<filesDir>/home`, `TMPDIR=<cacheDir>`, `PREFIX=<filesDir>/usr`
  and `TERMULAA_APP_SOCKET=<filesDir>/app.sock` (the app's bridge, below).
  The app rewrites `~/.profile` at each start: it defines `termulaa` (the
  binary's path changes with every update), `pkg`, and loads the functions
  `pkg` writes.

## Packages: `pkg install curl`

Stock Android has no curl, wget or jq. `termulaa pkg install <name>` (or
`pkg install <name>` in a command on the phone) installs them from Termux's
repository, the way Termux's own `pkg` does:

- It fetches `Packages` for aarch64 (kept a day; `pkg update` refreshes it),
  resolves dependencies, downloads each `.deb`, checks its SHA-256 against the
  list (fetched over HTTPS; the repository's GPG signature is not checked) and
  unpacks the files under `data/data/com.termux/files/usr/` into `$PREFIX`.
  Symlinks into Termux's prefix are pointed at ours.
- Android refuses to execute a file an app wrote (W^X, API 29+), and Termux
  escapes that only by targeting API 28. So nothing is executed directly:
  `pkg` writes `$PREFIX/etc/termulaa-pkg.sh` with a shell function per program
  in `$PREFIX/bin`, which runs it through the system loader,
  `LD_LIBRARY_PATH=$PREFIX/lib /system/bin/linker64 $PREFIX/bin/<name>`.
  Shell scripts with an `sh` shebang run through `/system/bin/sh`. Loading a
  file into memory is still allowed; only `execve` of it is not.
- `CURL_CA_BUNDLE` and `SSL_CERT_FILE` point at the `ca-certificates`
  package's bundle, because Termux's builds look for it in Termux's prefix.
- `pkg list`, `pkg remove <name>`.

Limits: programs are reachable by name only from the shell (functions), not
when another program execs them by path or name; programs whose names are not
shell identifiers (`curl-config`) get no function; packages that hard-code
other paths in Termux's prefix (data files, helpers they exec) may not work.
curl (nine packages, about 4.5 MB to download) and jq work.

## Other apps' logs: `termulaa phone logs`

Android keeps each app's files and its lines of logcat to itself, and only adb
grants `READ_LOGS`. An app of ours can instead share its logs with termulaa
alone, and a session reads them with
`termulaa exec phone -- 'termulaa phone logs <package> [<name>]'`.

- **The app** declares a permission that only an app signed with termulaa's
  private key may hold (Android 12+; `knownCerts` is the key's SHA-256, in
  android/README.md, "Signing"), and a provider behind it at
  `content://<package>.logs/<name>`: `list` names the rest, one per line, and
  `logcat` is the app's own lines, which an app may always read. A file is
  returned as is; anything made on the spot goes through a pipe.

  ```xml
  <permission android:name="<package>.permission.SHARE_LOGS"
      android:protectionLevel="signature|knownSigner"
      android:knownCerts="26e451d29eed939d0855891860a16745612d627d3e6be9cac71e8fbf4e02a0bc" />
  <provider android:name=".LogsProvider" android:authorities="<package>.logs"
      android:exported="true" android:readPermission="<package>.permission.SHARE_LOGS" />
  ```

  termulaa's own `LogsProvider` (`agent.log`, `logcat`) is the reference.
- **termulaa** asks for that permission and declares the package in
  `<queries>` (both per app, in its manifest), so a new app needs a termulaa
  release too. Android grants the permission whichever app is installed first.
- **The bridge.** Only the app can use a provider, so `AppBridge` listens on
  `<filesDir>/app.sock`, answers only the app's own user id, and takes one
  request per connection: `read <content-uri>\n`, answered by `ok\n` and the
  bytes or `error <why>\n`. `termulaa phone logs` and `termulaa phone read
  <content-uri>` speak it.

Checked on the emulator with a stand-in app signed with another key: termulaa
read its list, a file and its logcat lines, an unknown name and an app that
is not installed came back as errors, and adb's shell was refused.

## Known limits

- Android 12+ kills "phantom" child processes past 32 across all apps, or ones
  using much CPU in the background. The service restarts what was killed. If it
  keeps happening: Developer options > Disable child process restrictions
  (Android 14+), or on 12–13
  `adb shell device_config put activity_manager max_phantom_processes 2147483647`.
- On Android 14+ the Wi-Fi lock no longer holds with the screen off; the
  battery exemption and the tunnel keepalives carry it.

## Termux

Termux itself is not needed. Without the app, the same binary also runs in
Termux: `install.sh` fetches the android build there (`uname -o` says Android), and the release lists
`android/arm64` in `amarit.json`, so it keeps itself current.
