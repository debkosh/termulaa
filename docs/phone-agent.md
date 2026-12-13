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
- **Pairing.** Settings > This phone takes a dashboard "Pair a computer" code
  and a machine name; the app runs the binary once with
  `-rc-save -rc-code … -rc-label …`, so the token lands in
  `<filesDir>/home/.termulaa/rc.json`. memd mints codes only for a browser
  session, so the app cannot mint its own.
- **Staying up** (`agent/AgentService.kt`), following what termux-wake-lock
  does: a `specialUse` foreground service (it may start at boot and is not cut
  off after 6 hours, unlike `dataSync`) runs the server and the agent and
  restarts either with backoff; holds a partial wake lock and a
  `WIFI_MODE_FULL_HIGH_PERF` Wi-Fi lock; asks for the battery-optimisation
  exemption when switched on; starts at boot and after an update
  (`AgentBootReceiver`); and `AgentWorker` restarts it every 15 minutes if it is
  wanted and gone. The notification has a Stop action.
- **The shell.** Commands run as the app's user under `/system/bin/sh` with
  `HOME=<filesDir>/home` and `TMPDIR=<cacheDir>`. Stock Android has no curl or
  wget; toybox `nc` does plain HTTP:
  `printf 'GET /json/info HTTP/1.0\r\n\r\n' | nc -w 5 192.168.1.6 80`.

## Known limits

- Android 12+ kills "phantom" child processes past 32 across all apps, or ones
  using much CPU in the background. The service restarts what was killed. If it
  keeps happening: Developer options > Disable child process restrictions
  (Android 14+), or on 12–13
  `adb shell device_config put activity_manager max_phantom_processes 2147483647`.
- On Android 14+ the Wi-Fi lock no longer holds with the screen off; the
  battery exemption and the tunnel keepalives carry it.

## Termux

Without the app, the same binary runs in Termux. `install.sh` fetches the
android build there (`uname -o` says Android), and the release lists
`android/arm64` in `amarit.json`, so it keeps itself current.
