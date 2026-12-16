package com.debkosh.termulaa.ui

import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import com.debkosh.termulaa.data.Agent
import com.debkosh.termulaa.data.AgentMessage
import com.debkosh.termulaa.data.AgentRow
import com.debkosh.termulaa.data.Ask
import com.debkosh.termulaa.data.MachineAgents
import com.debkosh.termulaa.push.HistoryEntry
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner

@RunWith(RobolectricTestRunner::class)
class AgentsScreenTest {

    @get:Rule
    val compose = createRoboComposeRule()

    private val on = MachineAgents("m1", "asha-laptop", 0, emptyList(), url = "/rc/t/x/")
    private val off = on.copy(url = null)
    private val ask = Ask("q1", "Wants to run the database change", "npm run migrate")
    private val checkout = Agent("a1", "shop: checkout", "Claude Code", state = Agent.NEEDS, at = 10, can_reply = true, ask = ask)

    private fun row(agent: Agent, machine: MachineAgents = on) = AgentRow(agent, machine, machine.label)

    private fun list(vararg rows: AgentRow, onReply: (AgentRow) -> Unit = {}, onAnswer: (AgentRow, Ask, Boolean) -> Unit = { _, _, _ -> }) =
        compose.setContent { TermulaaTheme { AgentsScreen(rows.toList(), HomeUiState(), onReply = onReply, onAnswer = onAnswer) } }

    private fun thread(row: AgentRow) = compose.setContent { TermulaaTheme { AgentThread(row, nowMillis = 0) } }

    @Test
    fun groupsShowOnlyWhenTheyHaveAgents() {
        list(row(checkout), row(Agent("a2", "shop: slow search", "Codex", state = Agent.WORKING)))
        compose.onNodeWithText("Needs you").assertIsDisplayed()
        compose.onNodeWithText("Working").assertIsDisplayed()
        compose.onAllNodesWithText("Finished").assertCountEquals(0)
        compose.onNodeWithText("Wants to run the database change").assertIsDisplayed()
        compose.onNodeWithText("Codex on asha-laptop").assertIsDisplayed()
    }

    @Test
    fun aPermissionIsAnsweredFromTheList() {
        val said = mutableListOf<String>()
        list(row(checkout), onReply = { said += "reply" }, onAnswer = { r, a, allow -> said += "${r.agent.id} ${a.id} $allow" })
        compose.onNodeWithText("Allow").performClick()
        compose.onNodeWithText("Deny").performClick()
        compose.onNodeWithText("Reply").performClick()
        assertEquals(listOf("a1 q1 true", "a1 q1 false", "reply"), said)
    }

    @Test
    fun anOfflineMachinesAgentIsShownButNotAnswered() {
        list(row(checkout, off))
        compose.onNodeWithText("Wants to run the database change · asha-laptop is offline").assertIsDisplayed()
        compose.onAllNodesWithText("Allow").assertCountEquals(0)
    }

    @Test
    fun aThreadShowsTheCommandAndWaysToAnswer() {
        thread(row(checkout.copy(pane = "%3", link = "https://claude.ai/code/session_1",
            messages = listOf(AgentMessage("1", 1, title = "The new checkout is ready.")))))
        compose.onNodeWithText("npm run migrate").assertIsDisplayed()
        compose.onNodeWithText("The new checkout is ready.").assertIsDisplayed()
        listOf("Allow", "Deny", "Open terminal", "Open in Claude").forEach { compose.onNodeWithText(it).assertIsDisplayed() }
        compose.onNodeWithTag("reply").assertIsDisplayed()
        compose.onNodeWithTag("call").assertIsDisplayed()
    }

    @Test
    fun withoutATerminalItIsStillAnsweredAndCalled() {
        thread(row(checkout))
        compose.onAllNodesWithText("Open terminal").assertCountEquals(0)
        listOf("reply", "call", "ask").forEach { compose.onNodeWithTag(it).assertIsDisplayed() }
    }

    @Test
    fun whatCannotBeAnsweredHereSaysWhere() {
        thread(row(checkout.copy(can_reply = false)))
        compose.onNodeWithText("Answer this one on asha-laptop.").assertIsDisplayed()
        listOf("reply", "call").forEach { compose.onAllNodesWithTag(it).assertCountEquals(0) }
        compose.onAllNodesWithText("Allow").assertCountEquals(0)
    }

    @Test
    fun callsStandBetweenTheMessagesAndTheirLinesAreLeftOut() {
        val agent = Agent("a", "x", messages = listOf(
            AgentMessage("1", 10, title = "Ready?"),
            AgentMessage("2", 20, "you", title = "[call] Asha answered your notification by phone."),
            AgentMessage("3", 30, "you", title = "[voice] yes, go on"),
        ))
        val call = HistoryEntry("c", 20, "info", "x", "Incoming call, 2 min", kind = HistoryEntry.CALL)
        val lines = threadLines(agent, listOf(call))
        assertEquals(listOf("3", "c", "1"), lines.map { it.id })
        assertEquals("yes, go on", (lines[0] as ThreadLine.Said).message.title)
    }
}
