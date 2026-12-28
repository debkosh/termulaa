package com.debkosh.termulaa.ui

import android.content.ClipboardManager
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
import com.debkosh.termulaa.data.MachineAgents
import com.debkosh.termulaa.data.Reply
import com.debkosh.termulaa.data.WireJson
import com.debkosh.termulaa.push.HistoryEntry
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment

@RunWith(RobolectricTestRunner::class)
class AgentsScreenTest {

    @get:Rule
    val compose = createRoboComposeRule()

    private val on = MachineAgents("m1", "asha-laptop", 0, emptyList(), url = "/rc/t/x/")
    private val off = on.copy(url = null)
    private val checkout = Agent("a1", "shop: checkout", state = Agent.NEEDS, at = 10, last = "Migrate now?", can_reply = true)

    private fun row(agent: Agent, machine: MachineAgents = on) = AgentRow(agent, machine, machine.label)

    private fun list(vararg rows: AgentRow) =
        compose.setContent { TermulaaTheme { AgentsScreen(rows.toList(), HomeUiState()) } }

    private fun thread(row: AgentRow) = compose.setContent { TermulaaTheme { AgentThread(row, nowMillis = 0) } }

    @Test
    fun groupsShowOnlyWhenTheyHaveAgents() {
        list(row(checkout))
        compose.onNodeWithText("Needs you").assertIsDisplayed()
        compose.onNodeWithText("Migrate now?").assertIsDisplayed()
        compose.onAllNodesWithText("Earlier").assertCountEquals(0)
    }

    /** A machine that still runs 0.17 sends "working" and an "ask", which is its last message too. */
    @Test
    fun anAgentOfAnOlderMachineIsShownPlainly() {
        val sent = """{"id":"a2","agent":"Claude Code","state":"working","last":"Run make?","can_reply":true,"ask":{"id":"q","title":"Run make?"}}"""
        val old = WireJson.decodeFromString(Agent.serializer(), sent)
        list(row(old))
        compose.onNodeWithText("Earlier").assertIsDisplayed()
        compose.onNodeWithText("Run make?").assertIsDisplayed()
    }

    @Test
    fun hisOwnWordsShowWithoutTheirMark() {
        list(row(checkout.copy(last = "[phone] Yes")), row(checkout.copy(id = "a2", last = "[call ended] Asha hung up.")))
        listOf("Yes", "Asha hung up.").forEach { compose.onNodeWithText(it).assertIsDisplayed() }
    }

    @Test
    fun anOfflineMachinesAgentIsShown() {
        list(row(checkout, off))
        compose.onNodeWithText("Migrate now? · asha-laptop is offline").assertIsDisplayed()
    }

    @Test
    fun aThreadShowsWhatWasSaidAndWaysToAnswer() {
        thread(row(checkout.copy(terminal = true, link = "https://claude.ai/code/session_1",
            messages = listOf(AgentMessage("1", 1, title = "The new checkout is ready.")))))
        compose.onNodeWithText("The new checkout is ready.").assertIsDisplayed()
        listOf("Open terminal", "Open in Claude").forEach { compose.onNodeWithText(it).assertIsDisplayed() }
        compose.onNodeWithTag("reply").assertIsDisplayed()
        compose.onNodeWithTag("call").assertIsDisplayed()
    }

    @Test
    fun withoutATerminalItIsStillAnsweredAndCalled() {
        thread(row(checkout))
        compose.onAllNodesWithText("Open terminal").assertCountEquals(0)
        listOf("reply", "call").forEach { compose.onNodeWithTag(it).assertIsDisplayed() }
    }

    @Test
    fun whatCannotBeAnsweredHereSaysWhere() {
        thread(row(checkout.copy(can_reply = false)))
        compose.onNodeWithText("Answer this one on asha-laptop.").assertIsDisplayed()
        listOf("reply", "call").forEach { compose.onAllNodesWithTag(it).assertCountEquals(0) }
    }

    @Test
    fun oneAnsweredByItsLinkHasThatButtonAlone() {
        thread(row(checkout.copy(can_reply = false, reply = Reply.LINK, link = "https://claude.ai/code/session_1")))
        compose.onNodeWithText("Open in Claude").assertIsDisplayed()
        listOf("reply", "why-not").forEach { compose.onAllNodesWithTag(it).assertCountEquals(0) }
    }

    @Test
    fun aDialogOnlyTheComputerCanAnswerStillOpensItsTerminal() {
        thread(row(checkout.copy(can_reply = false, terminal = true)))
        compose.onNodeWithText("Answer this one on asha-laptop.").assertIsDisplayed()
        compose.onNodeWithText("Open terminal").assertIsDisplayed()
    }

    @Test
    fun whatItSaidIsShownOnce() {
        thread(row(Agent("a", "x", messages = listOf(
            AgentMessage("1", 1, title = "Dark or light header?", body = "Both are built. Dark or light header?"),
            AgentMessage("2", 2, title = "Wants to run a command", body = "make")))))
        compose.onNodeWithText("Both are built. Dark or light header?").assertIsDisplayed()
        compose.onAllNodesWithText("Dark or light header?").assertCountEquals(0)
        compose.onNodeWithText("Wants to run a command").assertIsDisplayed()
        compose.onNodeWithText("make").assertIsDisplayed()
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

    @Test
    fun aCommandIsCopiedAlone() {
        thread(row(Agent("a", "x", messages = listOf(
            AgentMessage("1", 1, title = "Please unlock the keys.", body = "It asks once.", command = "keykosh unlock")))))
        compose.onNodeWithText("keykosh unlock").assertIsDisplayed()
        compose.onNodeWithText("Copy").performClick()
        compose.onNodeWithText("Copied").assertIsDisplayed()
        val clips = RuntimeEnvironment.getApplication().getSystemService(ClipboardManager::class.java)
        assertEquals("keykosh unlock", clips.primaryClip!!.getItemAt(0).text)
    }

    @Test
    fun aSignInOpensTheBrowser() {
        var opened = 0
        compose.setContent {
            TermulaaTheme {
                AgentThread(row(checkout.copy(can_reply = false, reply = Reply.LINK, link = "http://10.0.0.2/rc/t/x/browser")),
                    nowMillis = 0, page = "browser", onLink = { opened++ })
            }
        }
        compose.onNodeWithText("Open the browser").performClick()
        assertEquals(1, opened)
    }
}
