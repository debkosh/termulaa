package com.debkosh.termulaa.agent

import android.content.ContentProvider
import android.content.ContentValues
import android.net.Uri
import android.os.ParcelFileDescriptor
import java.io.File
import java.io.FileNotFoundException

/**
 * The app's own logs at content://com.debkosh.termulaa.logs/<name>, in the shape other
 * apps use to share theirs with termulaa (docs/phone-agent.md, "Other apps' logs").
 * `list` names the rest, one per line; `logcat` is the app's own lines of Android's log.
 */
class LogsProvider : ContentProvider() {

    override fun onCreate() = true

    override fun openFile(uri: Uri, mode: String): ParcelFileDescriptor {
        val ctx = context ?: throw FileNotFoundException(uri.toString())
        return when (val name = uri.lastPathSegment) {
            "list" -> text("agent.log\nlogcat\n")
            "agent.log" -> ParcelFileDescriptor.open(File(ctx.filesDir, "agent.log"), ParcelFileDescriptor.MODE_READ_ONLY)
            "logcat" -> logcat()
            else -> throw FileNotFoundException("no log named $name; read list")
        }
    }

    override fun getType(uri: Uri) = "text/plain"
    override fun query(uri: Uri, p: Array<String>?, s: String?, a: Array<String>?, o: String?) = null
    override fun insert(uri: Uri, values: ContentValues?) = null
    override fun delete(uri: Uri, s: String?, a: Array<String>?) = 0
    override fun update(uri: Uri, v: ContentValues?, s: String?, a: Array<String>?) = 0

    companion object {
        fun text(s: String): ParcelFileDescriptor = pipe { it.write(s.toByteArray()) }

        /** An app may read its own lines of Android's log without any permission. */
        fun logcat(): ParcelFileDescriptor = pipe { out ->
            val p = ProcessBuilder("/system/bin/logcat", "-d", "-v", "time").redirectErrorStream(true).start()
            p.inputStream.use { it.copyTo(out) }
            p.waitFor()
        }

        private fun pipe(write: (ParcelFileDescriptor.AutoCloseOutputStream) -> Unit): ParcelFileDescriptor {
            val (read, writeEnd) = ParcelFileDescriptor.createPipe()
            Thread {
                ParcelFileDescriptor.AutoCloseOutputStream(writeEnd).use { runCatching { write(it) } }
            }.start()
            return read
        }
    }
}
