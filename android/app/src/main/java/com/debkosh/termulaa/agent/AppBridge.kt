package com.debkosh.termulaa.agent

import android.content.Context
import android.net.LocalServerSocket
import android.net.LocalSocket
import android.net.LocalSocketAddress
import androidx.core.net.toUri
import android.os.Process
import android.util.Log
import java.io.File
import java.io.FileNotFoundException
import java.io.InputStream

/**
 * Lets the phone's own sessions ask the app for what only an app can reach, such as
 * another app's shared logs (`termulaa phone`, docs/phone-agent.md). One request per
 * connection, on a socket file in app-private storage; only this app's processes may ask.
 *
 * Request: `read <content-uri>\n`. Reply: `ok\n` and the bytes, or `error <why>\n`.
 */
class AppBridge(private val context: Context, private val path: File) : Thread("agent-bridge") {

    private val bound = LocalSocket()
    private val server: LocalServerSocket
    @Volatile private var stopped = false

    init {
        path.delete()
        bound.bind(LocalSocketAddress(path.path, LocalSocketAddress.Namespace.FILESYSTEM))
        server = LocalServerSocket(bound.fileDescriptor)
        isDaemon = true
    }

    override fun run() {
        while (!stopped) {
            val conn = try { server.accept() } catch (e: Exception) { if (stopped) return else continue }
            if (stopped) { conn.close(); return }
            Thread({ conn.use { serve(it) } }, "agent-bridge-conn").apply { isDaemon = true }.start()
        }
    }

    /** accept() does not return when its socket closes, so a connection of our own wakes it. */
    fun halt() {
        stopped = true
        runCatching { LocalSocket().use { it.connect(LocalSocketAddress(path.path, LocalSocketAddress.Namespace.FILESYSTEM)) } }
        runCatching { server.close() }
        runCatching { bound.close() }
        path.delete()
    }

    private fun serve(conn: LocalSocket) {
        if (conn.peerCredentials.uid != Process.myUid()) return
        val out = conn.outputStream
        val request = readLine(conn.inputStream) ?: return
        val uri = request.removePrefix("read ").trim()
        if (!request.startsWith("read ") || !uri.startsWith("content://")) {
            out.write("error expected: read content://...\n".toByteArray())
            return
        }
        val input = try {
            context.contentResolver.openInputStream(uri.toUri())
                ?: throw FileNotFoundException("the app gave nothing")
        } catch (e: SecurityException) {
            out.write("error not allowed to read $uri: ${e.message}\n".toByteArray())
            return
        } catch (e: Exception) {
            out.write("error cannot read $uri: ${e.message}\n".toByteArray())
            return
        }
        try {
            input.use {
                out.write("ok\n".toByteArray())
                it.copyTo(out)
            }
        } catch (e: Exception) {
            Log.w("AppBridge", "reading $uri: ${e.message}")
        }
    }

    private fun readLine(input: InputStream): String? {
        val line = StringBuilder()
        while (line.length < 4096) {
            val b = input.read()
            if (b < 0) return null
            if (b == '\n'.code) return line.toString()
            line.append(b.toChar())
        }
        return null
    }
}
