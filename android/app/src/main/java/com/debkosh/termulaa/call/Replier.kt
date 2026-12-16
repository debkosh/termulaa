package com.debkosh.termulaa.call

import com.debkosh.termulaa.net.MachinesResult
import com.debkosh.termulaa.net.MemdClient
import com.debkosh.termulaa.net.MemdError
import com.debkosh.termulaa.net.Outcome
import com.debkosh.termulaa.push.Address
import java.io.IOException

/**
 * Answers a session: types the words into its tmux pane or termulaa tab,
 * through the machine's termulaa (POST api/type, docs/call.md). The
 * machine is found by its label among those connected now.
 */
class Replier(private val client: MemdClient) {

    private val urls = java.util.concurrent.ConcurrentHashMap<String, String>()

    /** Null when typed, else why not, said so he can hear it. */
    suspend fun send(to: Address, text: String): String? {
        val url = urls[to.machine] ?: lookUp(to.machine) ?: return "${to.machine} is not connected"
        return when (val out = client.typeInto(url, to.pane, text)) {
            is Outcome.Ok -> null
            is Outcome.Err -> {
                urls.remove(to.machine)
                // The machine may have reconnected under a new address: one more try.
                val again = lookUp(to.machine)
                if (again != null && again != url && client.typeInto(again, to.pane, text) is Outcome.Ok) null
                else "could not reach the session"
            }
        }
    }

    /** Has [machine] transcribe one recording with Whisper (POST api/transcribe). */
    suspend fun transcribe(machine: String, wav: ByteArray): Result<String> {
        var url = urls[machine] ?: lookUp(machine) ?: return Result.failure(IOException("$machine is not connected"))
        var out = client.transcribe(url, wav)
        if (out is Outcome.Err && out.error !is MemdError.Said) {
            urls.remove(machine)
            val again = lookUp(machine)
            if (again != null && again != url) {
                url = again
                out = client.transcribe(url, wav)
            }
        }
        return when (out) {
            is Outcome.Ok -> Result.success(out.value)
            is Outcome.Err -> Result.failure(IOException((out.error as? MemdError.Said)?.reason ?: "$machine could not transcribe it"))
        }
    }

    private var name: String? = null

    /** What to call the person in a call. */
    suspend fun caller(): String =
        name ?: client.session().valueOrNull()?.name?.also { name = it } ?: "The user"

    private suspend fun lookUp(machine: String): String? {
        val machines = (client.machines().valueOrNull() as? MachinesResult.Connected)?.machines ?: return null
        val url = machines.firstOrNull { it.label == machine }?.url ?: return null
        urls[machine] = url
        return url
    }
}
