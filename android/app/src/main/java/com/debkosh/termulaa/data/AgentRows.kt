package com.debkosh.termulaa.data

import com.debkosh.termulaa.push.Address
import com.debkosh.termulaa.push.Conversation
import com.debkosh.termulaa.push.History
import com.debkosh.termulaa.push.HistoryEntry

/** One agent as the app shows it, from a machine's list or from what it sent this phone. */
data class AgentRow(
    val agent: Agent,
    /** The machine that lists it; null for one known only by its notifications. */
    val machine: MachineAgents?,
    /** Its machine's name, "" when it never said. */
    val on: String,
    /** The machine keeps a list and this agent is no longer on it. */
    val ended: Boolean = false,
    /** Calls with it, made and missed. */
    val calls: List<HistoryEntry> = emptyList(),
) {
    /** Steady while the row lives, and unique: what the list and the navigation know it by. */
    val key: String get() = if (machine != null) "${machine.id}/${agent.id}" else agent.name

    val canAnswer: Boolean get() = agent.can_reply && !ended && (machine == null || machine.url != null)

    /** Its machine is off, or the server cannot be reached. */
    val offline: Boolean get() = machine != null && machine.url == null

    val address: Address get() = Address(on, agent.id, agent.pane, agent.reply)

    /** Why there is nothing to answer with, when not [canAnswer]. */
    val whyNot: String
        get() = when {
            ended -> "This agent has ended."
            agent.reply == Reply.NONE && agent.state != Agent.NEEDS -> "It does not ask for an answer."
            offline -> "$on is offline. Answer when it is back."
            agent.reply == Reply.WAIT -> if (agent.state == Agent.NEEDS) "It stopped waiting." else "It has your answer."
            agent.reply == Reply.TERMINAL -> "Its terminal is closed."
            on.isNotEmpty() -> "Answer this one on $on."
            else -> "This one only sends notifications."
        }
}

/**
 * Every agent: those the machines list, then those only the notifications
 * tell of, on a computer whose termulaa keeps no list. Newest first.
 */
fun agentRows(machines: List<MachineAgents>, entries: List<HistoryEntry>): List<AgentRow> {
    val listed = machines.flatMap { m -> m.agents.map { listedRow(m, it, entries) } }
    val others = History.conversations(entries)
        .filter { c -> c.entries.any { it.kind == HistoryEntry.MSG } && machines.none { it.tellsOf(c) } }
        .map { notifiedRow(it, ended = false) }
    return (listed + others).sortedByDescending { it.agent.at }
}

/** The agent with [key] in [agentRows]; or, for a notification's sender, the one that sent it. */
fun agentRow(key: String, machines: List<MachineAgents>, entries: List<HistoryEntry>): AgentRow? {
    for (m in machines) {
        m.agents.firstOrNull { a -> key == "${m.id}/${a.id}" || entries.any { it.sender == key && it.isFrom(m, a) } }
            ?.let { return listedRow(m, it, entries) }
    }
    val sent = entries.filter { it.sender == key }.ifEmpty { return null }
    return Conversation(key, sent).let { c -> notifiedRow(c, ended = machines.any { it.tellsOf(c) }) }
}

/** Whether this list was read since [c]'s newest message, so that an agent not on it has ended. */
private fun MachineAgents.tellsOf(c: Conversation): Boolean =
    label == c.address?.machine && readAt / 1000 >= c.latest.at

/** A notification's key is its agent's id. */
private fun HistoryEntry.isFrom(m: MachineAgents, agent: Agent) = machine == m.label && key == agent.id

private fun listedRow(m: MachineAgents, agent: Agent, entries: List<HistoryEntry>): AgentRow {
    val names = entries.filter { it.isFrom(m, agent) }.map { it.sender }.toSet()
    return AgentRow(agent, m, m.label, calls = entries.filter { it.kind == HistoryEntry.CALL && it.sender in names })
}

private fun notifiedRow(c: Conversation, ended: Boolean): AgentRow {
    val said = c.entries.filter { it.kind != HistoryEntry.CALL }
    val latest = said.firstOrNull() ?: c.latest
    val stands = latest.kind == HistoryEntry.MSG && !latest.taken
    val address = c.address
    val agent = Agent(
        id = address?.id.orEmpty(),
        name = c.sender,
        state = if (stands && latest.level != "info" && !ended) Agent.NEEDS else Agent.FINISHED,
        at = latest.at,
        last = latest.title,
        level = latest.level,
        link = c.entries.firstOrNull { it.link.isNotEmpty() }?.link.orEmpty(),
        reply = address?.reply.orEmpty(),
        can_reply = when (address?.reply) {
            Reply.WAIT -> stands
            Reply.TERMINAL -> true
            "" -> address.pane.isNotEmpty()
            else -> false
        },
        pane = address?.pane.orEmpty(),
        messages = said.reversed().map {
            AgentMessage(it.id, it.at, if (it.kind == HistoryEntry.MINE) "you" else "agent", it.level, it.title, it.body)
        },
    )
    return AgentRow(agent, null, address?.machine.orEmpty(), ended, c.entries.filter { it.kind == HistoryEntry.CALL })
}
