package com.debkosh.termulaa.ui

import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.debkosh.termulaa.AppGraph
import com.debkosh.termulaa.data.Agent
import com.debkosh.termulaa.data.AgentMessage
import com.debkosh.termulaa.data.AgentRow
import com.debkosh.termulaa.data.MachineAgents
import com.debkosh.termulaa.data.MachineRow
import com.debkosh.termulaa.data.TabInfo
import com.debkosh.termulaa.push.HistoryEntry
import com.debkosh.termulaa.push.PushMessage
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

/**
 * Not a check: renders the screens with sample agents, machines and messages and
 * saves a screenshot of each to /sdcard/Download/tour-*.png, for a
 * person to look at. Run on demand with -e class ...ScreensTour.
 */
@RunWith(AndroidJUnit4::class)
class ScreensTour {
    @get:Rule val rule = createComposeRule()

    private val inst = InstrumentationRegistry.getInstrumentation()
    private val context = inst.targetContext
    private val graph = AppGraph.get(context)

    private fun shot(name: String) {
        rule.waitForIdle()
        Thread.sleep(600)
        capture(name)
    }

    // The shell may write to /sdcard/Download, which outlives the test run.
    private fun capture(name: String) {
        val pfd = inst.uiAutomation.executeShellCommand("screencap -p /sdcard/Download/tour-$name.png")
        android.os.ParcelFileDescriptor.AutoCloseInputStream(pfd).use { it.readBytes() }
    }

    private val now = System.currentTimeMillis()
    private val laptop = MachineAgents("m1", "asha-laptop", now, emptyList(), url = "/")
    private val mini = MachineAgents("m2", "asha-mini", now, emptyList())

    private fun ago(minutes: Long) = now / 1000 - minutes * 60

    private val checkout = AgentRow(
        Agent("1", "shop: checkout", state = Agent.NEEDS, at = ago(2), can_reply = true, pane = "%1",
            link = "https://claude.ai/code/session_1",
            last = "Shall I run the database change?",
            messages = listOf(
                AgentMessage("1", ago(12), title = "The new checkout is ready and its tests pass. It needs one database change."),
                AgentMessage("2", ago(9), "you", title = "Is it safe to undo?"),
                AgentMessage("3", ago(8), title = "Yes. It only adds a column, and I have the command to remove it."),
                AgentMessage("4", ago(2), level = "decision", title = "Shall I run the database change?"),
            )),
        laptop, "asha-laptop",
        calls = listOf(HistoryEntry("c", ago(10), "info", "shop: checkout", "Missed call", kind = HistoryEntry.CALL)),
    )
    private val rows = listOf(
        checkout,
        AgentRow(Agent("2", "blog: new theme", state = Agent.NEEDS, at = ago(14), level = "blocker",
            last = "Dark or light header?", can_reply = true), laptop, "asha-laptop"),
        AgentRow(Agent("3", "shop: slow search", state = Agent.FINISHED, at = ago(20), last = "Search answers in 40 ms now"), laptop, "asha-laptop"),
        AgentRow(Agent("4", "nightly backup", state = Agent.FINISHED, at = ago(180), last = "Backed up 41 GB"), mini, "asha-mini"),
    )

    private fun tabs(vararg names: String) = names.map { TabInfo(it, it) }

    private val machines = listOf(
        MachineRow("m1", "asha-laptop", true, "/", tabs("shop", "shop: server", "blog"), now - 60_000, false, false, null, true),
        MachineRow("m2", "asha-mini", false, null, null, null, false, false, now - 7_200_000, true),
    )

    @Test fun tour() {
        val state = HomeUiState(rows = machines)
        val thread = androidx.compose.runtime.mutableStateOf(false)
        rule.setContent {
            TermulaaTheme {
                if (thread.value) AgentThread(checkout, now)
                else HomeScreen { tab ->
                    when (tab) {
                        HomeTab.AGENTS -> AgentsScreen(rows, state)
                        HomeTab.TERMINALS -> TerminalsScreen(state)
                        HomeTab.SETTINGS -> SettingsScreen {}
                    }
                }
            }
        }
        shot("1-agents")
        rule.onNodeWithTag("tab-Terminals").performClick()
        shot("2-terminals")
        rule.onNodeWithTag("tab-Settings").performClick()
        shot("3-settings")
        thread.value = true
        shot("4-agent")
    }

    @Test fun callScreen() {
        graph.pushStore.availability = com.debkosh.termulaa.push.PushStore.Availability.RING
        val s = com.debkosh.termulaa.call.CallState("[project-b] testing", outgoing = false, ringing = false,
            since = System.currentTimeMillis() - 83_000, doing = "Sent", lines = listOf(
                com.debkosh.termulaa.call.CallLine(false, "The UI tests are done. Should I hold the testing window for two hours?"),
                com.debkosh.termulaa.call.CallLine(true, "Yes, but first ask ux if any screenshots are pending."),
                com.debkosh.termulaa.call.CallLine(false, "Asking ux now. I will tell you what they say."),
            ))
        val shown = androidx.compose.runtime.mutableStateOf(s)
        rule.setContent {
            TermulaaTheme { com.debkosh.termulaa.call.CallScreen(shown.value, {}, {}, {}, {}, {}) }
        }
        shot("7-call")
        shown.value = s.copy(ringing = true, lines = emptyList())
        shot("8-ringing")
    }

    @Test fun settings() {
        graph.pushStore.setUp()
        graph.pushStore.enabled = true
        rule.setContent {
            TermulaaTheme {
                HomeScreen { SettingsScreen { if (it == SettingsSection.CALLS) CallSettings() else PushSettings() } }
            }
        }
        rule.onNodeWithTag("settings-NOTIFICATIONS").performClick()
        shot("5-settings-notifications")
        rule.onNodeWithContentDescription("Back to Settings").performClick()
        rule.onNodeWithTag("settings-CALLS").performClick()
        shot("6-settings-calls")
    }

    @Test fun popup() {
        inst.uiAutomation.executeShellCommand("appops set ${context.packageName} SYSTEM_ALERT_WINDOW allow").close()
        Thread.sleep(500)
        graph.popup.show(PushMessage(level = "decision", from = "[project-b] release",
            title = "Ready to merge 0.9; it needs your yes.", body = "Changelog and screenshots are in the merge request."))
        graph.popup.show(PushMessage(level = "info", from = "[memd] phone notifications",
            title = "Notification channels are live in memd."), spoken = true)
        Thread.sleep(1500)
        capture("9-popup")
    }
}
