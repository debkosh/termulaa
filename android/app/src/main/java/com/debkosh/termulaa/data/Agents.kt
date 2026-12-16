package com.debkosh.termulaa.data

import kotlinx.serialization.Serializable

/**
 * One agent, or script, as its machine tells it (docs/agents.md, "The machine's
 * API"). The website reads the same list.
 */
@Serializable
data class Agent(
    val id: String,
    val name: String = "",
    val state: String = FINISHED,
    /** Unix seconds of its newest message. */
    val at: Long = 0,
    val last: String = "",
    val level: String = "",
    val link: String = "",
    /** Whether an answer can reach it now. */
    val can_reply: Boolean = false,
    /** Whether it has a terminal to open. termulaa 0.17.0 does not say, but gives its [pane]. */
    val terminal: Boolean = false,
    /** Where a termulaa before 0.17 types an answer. */
    val pane: String = "",
    /** Oldest first. Only a single agent is read with them. */
    val messages: List<AgentMessage> = emptyList(),
) {
    companion object {
        const val NEEDS = "needs"
        const val FINISHED = "finished"
    }
}

@Serializable
data class AgentMessage(
    val id: String,
    val at: Long = 0,
    val who: String = "agent",
    val level: String = "",
    val title: String = "",
    val body: String = "",
) {
    val mine: Boolean get() = who == "you"
}

@Serializable
data class AgentsResponse(val agents: List<Agent> = emptyList())
