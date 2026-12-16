package com.debkosh.termulaa.data

import com.debkosh.termulaa.net.MemdClient
import com.debkosh.termulaa.net.MemdError
import com.debkosh.termulaa.net.Outcome
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable
import kotlinx.serialization.Transient
import kotlinx.serialization.builtins.ListSerializer
import java.io.File

/** The agents a machine had when its list was last read. */
@Serializable
data class MachineAgents(
    val id: String,
    val label: String,
    /** Epoch millis it was read. */
    val readAt: Long,
    val agents: List<Agent>,
    /** Where the machine is reached now; null when it is not. */
    @Transient val url: String? = null,
)

/**
 * The agents on every machine (docs/agents.md). The machines keep the lists;
 * this keeps what was last read of each, in a file that never leaves the
 * phone, so a machine that is off still shows its agents.
 */
class AgentsRepository(
    private val client: MemdClient,
    private val file: File,
    private val clock: () -> Long = System::currentTimeMillis,
) {
    private val _machines = MutableStateFlow(load())
    val machines: StateFlow<List<MachineAgents>> = _machines

    /**
     * Reads the list of each connected machine; the others keep their last
     * one. Each shows as it comes, so a slow machine holds up no other.
     */
    suspend fun refresh(connected: List<Machine>) = coroutineScope {
        change { kept -> kept.map { k -> k.copy(url = connected.firstOrNull { it.id == k.id }?.url) } }
        connected.forEach { m ->
            launch {
                val url = m.url ?: return@launch
                // A termulaa before 0.17 keeps no list, and then none is kept here.
                val agents = client.agents(url).valueOrNull() ?: return@launch
                change { kept ->
                    val old = kept.firstOrNull { it.id == m.id }
                    // One paired again under its old name has a new id.
                    val others = kept.filter { it.id != m.id && (it.url != null || it.label != m.label) }
                    others + MachineAgents(m.id, m.label, clock(), agents.withMessagesOf(old), url)
                }
            }
        }
    }

    /** The server cannot be reached, so no machine can. */
    fun unreachable() = change { kept -> kept.map { it.copy(url = null) } }

    /** Reads one agent with its messages, which are kept for when its machine is off. */
    suspend fun open(machineId: String, agentId: String) {
        val url = machines.value.firstOrNull { it.id == machineId }?.url ?: return
        set(machineId, client.agent(url, agentId).valueOrNull() ?: return)
    }

    private fun set(machineId: String, agent: Agent) = change { kept ->
        kept.map { m ->
            if (m.id != machineId) m else m.copy(agents = m.agents.map { if (it.id == agent.id) agent else it })
        }
    }

    /** Allows or denies what an agent asks. Null when done, else why not. */
    suspend fun answer(row: AgentRow, ask: Ask, allow: Boolean): String? {
        val machine = row.machine ?: return null
        val out = client.answer(machine.url ?: return "${row.on} is not connected.", row.agent.id, ask.id, allow)
        if (out is Outcome.Err) {
            return why(out.error, row)
        }
        // It goes on from here; the next read says how.
        set(machine.id, row.agent.copy(ask = null, state = Agent.WORKING))
        return null
    }

    /**
     * Gives [open] the tab that shows an agent's terminal, or "" for all of its
     * machine's when that runs termulaa 0.17.0. Null when it did, else why not.
     */
    suspend fun terminal(row: AgentRow, open: (tab: String) -> Unit): String? {
        val url = row.machine?.url ?: return "${row.on} is not connected."
        val tab = when (val out = client.terminal(url, row.agent.id)) {
            is Outcome.Ok -> out.value
            is Outcome.Err -> {
                val old = (out.error as? MemdError.Http)?.code == 404 && client.agent(url, row.agent.id) is Outcome.Ok
                if (!old) return why(out.error, row)
                ""
            }
        }
        open(tab)
        return null
    }

    /** Why a machine did not do it, as a sentence. */
    private fun why(error: MemdError, row: AgentRow): String = when {
        error is MemdError.Said -> error.reason.replaceFirstChar(Char::uppercase) + "."
        error is MemdError.Http && error.code == 404 -> "This agent has ended."
        else -> "Could not reach ${row.on}."
    }

    fun forget(machineId: String) = change { kept -> kept.filter { it.id != machineId } }

    fun clear() = change { emptyList() }

    private fun List<Agent>.withMessagesOf(old: MachineAgents?): List<Agent> {
        val messages = old?.agents.orEmpty().associate { it.id to it.messages }
        return map { it.copy(messages = messages[it.id].orEmpty()) }
    }

    private fun change(f: (List<MachineAgents>) -> List<MachineAgents>) {
        _machines.update(f)
        save()
    }

    @Synchronized
    private fun save() {
        val tmp = File(file.path + ".tmp")
        try {
            tmp.writeText(WireJson.encodeToString(ListSerializer(MachineAgents.serializer()), _machines.value))
            tmp.renameTo(file)
        } catch (_: java.io.IOException) {
            // The list in memory still works; it just will not survive a restart.
        }
    }

    private fun load(): List<MachineAgents> = try {
        if (file.exists()) WireJson.decodeFromString(ListSerializer(MachineAgents.serializer()), file.readText())
        else emptyList()
    } catch (_: Exception) {
        emptyList()
    }
}
