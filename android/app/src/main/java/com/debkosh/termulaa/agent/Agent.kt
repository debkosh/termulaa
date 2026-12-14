package com.debkosh.termulaa.agent

import android.content.Context
import java.io.File
import java.util.concurrent.TimeUnit

/**
 * This phone as a termulaa machine (docs/phone-agent.md): the Go binary the APK
 * carries as libtermulaa.so, run as a terminal server on a socket file in
 * app-private storage, which other apps cannot reach, plus the tunnel agent.
 */
class Agent(private val context: Context) {

    private val prefs = context.getSharedPreferences("agent", Context.MODE_PRIVATE)

    /** Extracted at install; the path changes with every update, so it is never stored. */
    val binary: File get() = File(context.applicationInfo.nativeLibraryDir, "libtermulaa.so")
    val home: File get() = File(context.filesDir, "home").apply { mkdirs() }
    val socket: File get() = File(context.filesDir, "t.sock")
    /** Where `termulaa pkg` installs Termux packages. */
    val prefix: File get() = File(context.filesDir, "usr")
    val log: File get() = File(context.filesDir, "agent.log")
    /** [AppBridge]'s socket, named to the shells as TERMULAA_APP_SOCKET. */
    val bridge: File get() = File(context.filesDir, "app.sock")
    private val rcState: File get() = File(home, ".termulaa/rc.json")

    val isPaired: Boolean get() = rcState.exists()

    var enabled: Boolean
        get() = prefs.getBoolean(K_ENABLED, false)
        set(v) = prefs.edit().putBoolean(K_ENABLED, v).apply()

    var label: String
        get() = prefs.getString(K_LABEL, null) ?: "phone"
        set(v) = prefs.edit().putString(K_LABEL, v).apply()

    fun serverCommand() = listOf(binary.path, "-socket", socket.path)

    fun agentCommand() = listOf(binary.path, "-rc", "-rc-target", socket.path)

    /** The shells get a home, a writable temp dir and Android's own PATH; there is no bash, so sh. */
    fun process(command: List<String>): ProcessBuilder = ProcessBuilder(command)
        .directory(home)
        .redirectErrorStream(true)
        .apply {
            environment()["HOME"] = home.path
            environment()["TMPDIR"] = context.cacheDir.path
            environment()["PREFIX"] = prefix.path
            environment()["TERMULAA_APP_SOCKET"] = bridge.path
            environment()["CURL_CA_BUNDLE"] = "${prefix.path}/etc/tls/cert.pem"
            environment()["SSL_CERT_FILE"] = "${prefix.path}/etc/tls/cert.pem"
            environment().remove("SHELL")
        }

    /**
     * Commands run as `sh -lc`, which reads ~/.profile: it names termulaa (its
     * path changes with every update, so this is rewritten at each start) and
     * the functions `termulaa pkg` writes for what it installed.
     */
    fun writeProfile() {
        File(home, ".profile").writeText(
            """
            |# Written by the termulaa app at each start.
            |termulaa() { "${binary.path}" "${'$'}@"; }
            |pkgload() { [ -f "${'$'}PREFIX/etc/termulaa-pkg.sh" ] && . "${'$'}PREFIX/etc/termulaa-pkg.sh"; }
            |pkg() { termulaa pkg "${'$'}@"; set -- ${'$'}?; pkgload; return ${'$'}1; }
            |pkgload
            |
            """.trimMargin(),
        )
    }

    /**
     * Trades a dashboard "Pair a computer" code for a tunnel token, saved to
     * rc.json under [home]. Returns null on success, else what the binary said.
     */
    fun pair(server: String, code: String, label: String): String? {
        val p = process(
            listOf(binary.path, "-rc-save", "-rc-server", server, "-rc-code", code.trim(), "-rc-label", label),
        ).start()
        val out = p.inputStream.bufferedReader().readText()
        if (!p.waitFor(60, TimeUnit.SECONDS)) {
            p.destroy()
            return "pairing timed out"
        }
        if (p.exitValue() != 0) return out.lines().lastOrNull { it.isNotBlank() }?.substringAfter("rc: ") ?: "pairing failed"
        this.label = label
        return null
    }

    fun unpair() {
        enabled = false
        rcState.delete()
    }

    /** The last lines of both processes' output, newest last. */
    fun tail(lines: Int = 12): String =
        if (log.exists()) log.readLines().takeLast(lines).joinToString("\n") else ""

    companion object {
        private const val K_ENABLED = "enabled"
        private const val K_LABEL = "label"
    }
}
