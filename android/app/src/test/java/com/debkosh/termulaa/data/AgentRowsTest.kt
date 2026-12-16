package com.debkosh.termulaa.data

import com.debkosh.termulaa.push.HistoryEntry
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AgentRowsTest {
    private val checkout = Agent("s1", "shop: checkout", state = Agent.NEEDS, at = 50, can_reply = true)
    private val laptop = MachineAgents("m1", "laptop", readAt = 100_000, agents = listOf(checkout), url = "/rc/t/x/")

    private fun sent(id: String, at: Long, from: String, title: String, level: String = "decision", machine: String = "",
        key: String = from, pane: String = "", kind: String = HistoryEntry.MSG, taken: Boolean = false) =
        HistoryEntry(id, at, level, from, title, machine = machine, key = key, pane = pane, kind = kind, taken = taken)

    @Test fun aListedAgentHasOneRowHoweverItIsNamedInNotifications() {
        val rows = agentRows(listOf(laptop), listOf(sent("n1", 40, "[shop] checkout", "Migrate?", machine = "laptop", key = "s1")))
        assertEquals(listOf("m1/s1"), rows.map { it.key })
        assertEquals("laptop", rows.single().on)
    }

    @Test fun aTappedNotificationFindsItsAgentByKeyAndMachine() {
        val n = sent("n1", 40, "[shop] checkout", "Migrate?", machine = "laptop", key = "s1")
        assertEquals("m1/s1", agentRow("[shop] checkout", listOf(laptop), listOf(n))?.key)
        assertEquals("m1/s1", agentRow("m1/s1", listOf(laptop), emptyList())?.key)
        // The same key on another machine is another agent.
        val other = agentRow("[shop] checkout", listOf(laptop), listOf(n.copy(machine = "desktop")))
        assertNull(other?.machine)
    }

    @Test fun aSenderNoMachineListsHasARowMadeOfItsNotifications() {
        val rows = agentRows(listOf(laptop), listOf(
            sent("n2", 70, "nightly backup", "Backed up 41 GB", level = "info"),
            sent("n1", 60, "nightly backup", "Disk is full", level = "blocker"),
        ))
        val backup = rows.first()
        assertEquals("nightly backup", backup.agent.name)
        assertEquals(Agent.FINISHED, backup.agent.state)
        assertEquals(listOf("Disk is full", "Backed up 41 GB"), backup.agent.messages.map { it.title })
        assertFalse(backup.canAnswer)
        assertEquals("This one only sends notifications.", backup.whyNot)
    }

    @Test fun oneOnAnOlderTermulaaNeedsYouUntilAnsweredAndIsAnsweredThroughItsTerminal() {
        val ask = sent("n1", 60, "ops", "Merge?", machine = "old-mac", pane = "%4")
        val row = agentRows(listOf(laptop), listOf(ask)).first()
        assertEquals(Agent.NEEDS, row.agent.state)
        assertTrue(row.canAnswer)
        assertEquals("%4", row.address.pane)
        val mine = sent("mine-1", 61, "ops", "Yes", kind = HistoryEntry.MINE)
        assertEquals(Agent.FINISHED, agentRows(emptyList(), listOf(mine, ask)).single().agent.state)
        assertEquals(Agent.FINISHED, agentRows(emptyList(), listOf(ask.copy(taken = true))).single().agent.state)
    }

    @Test fun aNotificationSaysHowItIsAnsweredBeforeItsMachineIsRead() {
        val n = sent("n1", 60, "ops", "Merge?", machine = "old-mac", pane = "%4")
        fun canAnswer(e: HistoryEntry) = agentRows(emptyList(), listOf(e)).single().canAnswer
        assertTrue(canAnswer(n.copy(reply = Reply.WAIT, pane = "")))
        assertFalse(canAnswer(n.copy(reply = Reply.WAIT, taken = true)))
        assertTrue(canAnswer(n.copy(reply = Reply.TERMINAL)))
        assertFalse(canAnswer(n.copy(reply = Reply.NONE)))
        assertFalse(canAnswer(n.copy(reply = Reply.LINK)))
    }

    @Test fun anAgentItsMachineNoLongerListsHasEnded() {
        val n = sent("n1", 60, "shop: emails", "Done?", machine = "laptop", key = "s9", pane = "%9")
        assertEquals(listOf("m1/s1"), agentRows(listOf(laptop), listOf(n)).map { it.key })
        val row = agentRow("shop: emails", listOf(laptop), listOf(n))!!
        assertFalse(row.canAnswer)
        assertEquals("This agent has ended.", row.whyNot)
        // A list read before the message says nothing about its sender.
        val early = laptop.copy(readAt = 30_000)
        assertTrue(agentRow("shop: emails", listOf(early), listOf(n))!!.canAnswer)
        assertEquals(2, agentRows(listOf(early), listOf(n)).size)
    }

    @Test fun callsShowWithTheirAgent() {
        val entries = listOf(
            sent("c1", 55, "[shop] checkout", "Missed call", kind = HistoryEntry.CALL),
            sent("n1", 40, "[shop] checkout", "Migrate?", machine = "laptop", key = "s1"),
            sent("c2", 30, "someone else", "Missed call", kind = HistoryEntry.CALL),
        )
        val rows = agentRows(listOf(laptop), entries)
        assertEquals(listOf("c1"), rows.single().calls.map { it.id })
    }

    @Test fun whyThereIsNothingToAnswerWith() {
        fun why(reply: String, state: String = Agent.NEEDS, on: MachineAgents = laptop) =
            AgentRow(checkout.copy(can_reply = false, reply = reply, state = state), on, "laptop").whyNot
        assertEquals("laptop is offline. Answer when it is back.", why(Reply.WAIT, on = laptop.copy(url = null)))
        assertEquals("It stopped waiting.", why(Reply.WAIT))
        assertEquals("It has your answer.", why(Reply.WAIT, Agent.FINISHED))
        assertEquals("Its terminal is closed.", why(Reply.TERMINAL))
        assertEquals("It does not ask for an answer.", why(Reply.NONE, Agent.FINISHED))
        // A permission, which is answered where it runs; and any agent of termulaa 0.17.
        assertEquals("Answer this one on laptop.", why(Reply.NONE))
        assertEquals("Answer this one on laptop.", why(""))
    }
}
