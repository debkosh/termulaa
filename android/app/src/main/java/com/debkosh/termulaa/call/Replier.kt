package com.debkosh.termulaa.call

import com.debkosh.termulaa.data.Agent
import com.debkosh.termulaa.net.MachinesResult
import com.debkosh.termulaa.net.MemdClient
import com.debkosh.termulaa.net.MemdError
import com.debkosh.termulaa.net.Outcome
import com.debkosh.termulaa.push.Address
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import java.io.IOException

/** How saying it went: [problem] is why it did not, in words he can hear; [later] that it is kept until the agent asks again. */
data class Sent(val problem: String? = null, val later: Boolean = false)

/**
 * Says something to an agent: its machine is told (POST api/agents/<id>/reply,
 * docs/agents.md) and knows how to reach it. The machine is found by its label
 * among those connected now.
 */
class Replier(private val client: MemdClient) {

    private val urls = java.util.concurrent.ConcurrentHashMap<String, String>()

    private val sending = Mutex()

    /**
     * One at a time, in the order of the calls: the next waits until this one has
     * arrived.
     */
    suspend fun send(to: Address, text: suspend () -> String): Sent =
        sending.withLock { withContext(Dispatchers.IO) { deliver(to, text()) } }

    private suspend fun deliver(to: Address, text: String): Sent {
        val url = urls[to.machine] ?: lookUp(to.machine) ?: return Sent("${to.machine} is not connected")
        val sent = say(url, to, text)
        if (sent.problem == null) return sent
        urls.remove(to.machine)
        // The machine may have reconnected under a new address: one more try.
        val again = lookUp(to.machine)
        if (again != null && again != url) return say(again, to, text)
        return sent
    }

    private suspend fun say(url: String, to: Address, text: String): Sent {
        var out = client.reply(url, to.id, text)
        if (out is Outcome.Err && (out.error as? MemdError.Http)?.code == 404) {
            if (client.agents(url) is Outcome.Ok) return Sent("it has ended")
            // A termulaa before 0.17 keeps no list, and types where it is told.
            if (to.pane.isEmpty()) return Sent("it can only be answered on ${to.machine}")
            out = client.typeInto(url, to.pane, text).map { true }
        }
        return when (out) {
            is Outcome.Ok -> Sent(later = !out.value)
            is Outcome.Err -> Sent((out.error as? MemdError.Said)?.reason ?: "could not reach it")
        }
    }

    /** The agent as its machine lists it now; null when it cannot be asked, or keeps no list. */
    suspend fun agent(to: Address): Agent? = lookUp(to.machine)?.let { client.agent(it, to.id).valueOrNull() }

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
