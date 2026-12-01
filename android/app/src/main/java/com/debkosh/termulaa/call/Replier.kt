package com.debkosh.termulaa.call

import com.debkosh.termulaa.net.AgentsResult
import com.debkosh.termulaa.net.MemdClient
import com.debkosh.termulaa.net.Outcome
import com.debkosh.termulaa.push.Address

/**
 * Answers a session: types the words into its tmux pane on its machine,
 * through the machine's termulaa agent (POST api/type, docs/call.md). The
 * machine is found by its label among the agents connected now.
 */
class Replier(private val client: MemdClient) {

    private val urls = HashMap<String, String>()

    /** Null when typed, else why not, said so he can hear it. */
    suspend fun send(to: Address, text: String): String? {
        val url = urls[to.machine] ?: lookUp(to.machine) ?: return "${to.machine} is not connected"
        return when (val out = client.typeInto(url, to.pane, text)) {
            is Outcome.Ok -> null
            is Outcome.Err -> {
                urls.remove(to.machine)
                // The agent may have reconnected under a new address: one more try.
                val again = lookUp(to.machine)
                if (again != null && again != url && client.typeInto(again, to.pane, text) is Outcome.Ok) null
                else "could not reach the session"
            }
        }
    }

    private suspend fun lookUp(machine: String): String? {
        val agents = (client.agents().valueOrNull() as? AgentsResult.Machines)?.agents ?: return null
        val url = agents.firstOrNull { it.label == machine }?.url ?: return null
        urls[machine] = url
        return url
    }
}
