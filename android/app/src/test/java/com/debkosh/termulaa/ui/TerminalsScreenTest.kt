package com.debkosh.termulaa.ui

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import com.debkosh.termulaa.data.MachineRow
import com.debkosh.termulaa.data.TabInfo
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner

@RunWith(RobolectricTestRunner::class)
class TerminalsScreenTest {

    @get:Rule
    val compose = createRoboComposeRule()

    private val now = 1_756_500_000_000L

    private fun online(id: String, label: String, vararg tabs: String) = MachineRow(
        id = id, label = label, online = true, machineUrl = "/rc/t/x/",
        tabs = tabs.map { TabInfo(id = "id-$it", name = it) }, lastOutput = now - 3 * 60_000, outputUnknown = false,
        unseen = false, offlineSince = null, notifyEnabled = true,
    )

    private val off = MachineRow(
        id = "ee55ff66", label = "home-mac", online = false, machineUrl = null,
        tabs = null, lastOutput = null, outputUnknown = false,
        unseen = false, offlineSince = now - 2 * 3_600_000, notifyEnabled = true,
    )

    private fun show(state: HomeUiState, onOpen: (MachineRow, TabInfo) -> Unit = { _, _ -> }, onNew: (MachineRow) -> Unit = {}) =
        compose.setContent { TermulaaTheme { TerminalsScreen(state, onOpen = onOpen, onNew = onNew) } }

    @Test
    fun eachMachineShowsItsTerminalsAndAnOfflineOneWhenItWasSeen() {
        show(HomeUiState(rows = listOf(online("aa", "laptop", "shop", "notes"), online("bb", "linux", "search"), off), nowMillis = now))
        compose.onNodeWithText("2 terminals · output 3m ago").assertIsDisplayed()
        compose.onNodeWithText("1 terminal · output 3m ago").assertIsDisplayed()
        compose.onNodeWithText("offline, last seen 2h ago").assertIsDisplayed()
        compose.onAllNodesWithText("New terminal").assertCountEquals(2)
        compose.onNodeWithText("Add a machine").assertIsDisplayed()
    }

    @Test
    fun aTerminalOpensAndANewOneIsAsked() {
        var opened = ""
        var asked = ""
        show(HomeUiState(rows = listOf(online("aa", "laptop", "shop")), nowMillis = now),
            onOpen = { m, t -> opened = "${m.id} ${t.id}" }, onNew = { asked = it.id })
        compose.onNodeWithText("shop").performClick()
        compose.onNodeWithText("New terminal").performClick()
        assertEquals("aa id-shop", opened)
        assertEquals("aa", asked)
    }

    @Test
    fun withNoMachinesItSaysHowToAddOne() {
        show(HomeUiState())
        compose.onNodeWithText("No machines yet").assertIsDisplayed()
        compose.onNodeWithTag("add-machine").assertIsDisplayed()
    }

    @Test
    fun aBannerSaysWhyTheListIsOld() {
        show(HomeUiState(banner = HomeBanner.RcDisabled))
        compose.onNodeWithText("Remote terminals are disabled on this server").assertIsDisplayed()
    }

    @Test
    fun aMachineWithAnOlderTermulaaSaysSo() {
        assertEquals("1 terminal · activity unavailable: update termulaa on this machine",
            metaLine(online("aa", "old", "x").copy(outputUnknown = true), now))
    }

    @Test
    fun aMachineWithABrowserOpensIt() {
        var opened = ""
        compose.setContent {
            TermulaaTheme {
                TerminalsScreen(HomeUiState(rows = listOf(online("aa", "laptop").copy(browser = true), online("bb", "linux")), nowMillis = now),
                    onBrowser = { opened = it.id })
            }
        }
        compose.onNodeWithText("Browser").performClick()
        assertEquals("aa", opened)
    }

    @Test
    fun aMacWithASharedScreenHasAButtonForIt() {
        var asked = ""
        val mac = online("aa", "studio", "shop").copy(screen = true)
        compose.setContent { TermulaaTheme { TerminalsScreen(HomeUiState(rows = listOf(mac, online("bb", "linux")), nowMillis = now), onScreen = { asked = it.id }) } }
        compose.onAllNodesWithText("Screen").assertCountEquals(1)
        compose.onNodeWithText("Screen").performClick()
        assertEquals("aa", asked)
    }
}
