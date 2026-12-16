package com.debkosh.termulaa.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.debkosh.termulaa.data.Agent
import com.debkosh.termulaa.data.AgentRow
import com.debkosh.termulaa.data.Ask

/** The Agents tab: every agent on every machine, those that need an answer first. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AgentsScreen(
    rows: List<AgentRow>,
    state: HomeUiState,
    onRefresh: () -> Unit = {},
    onOpen: (AgentRow) -> Unit = {},
    onReply: (AgentRow) -> Unit = {},
    onAnswer: (AgentRow, Ask, Boolean) -> Unit = { _, _, _ -> },
    onGoConnect: () -> Unit = {},
) {
    PullToRefreshBox(isRefreshing = state.refreshing, onRefresh = onRefresh, modifier = Modifier.fillMaxSize()) {
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp)) {
            state.banner?.let { banner -> item(key = "banner") { BannerCard(banner, onGoConnect) } }
            if (rows.isEmpty() && state.banner == null && !state.loading) {
                item(key = "empty") {
                    Column(Modifier.fillMaxWidth().padding(24.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                        Text("No agents yet", color = Palette.Text, modifier = Modifier.padding(top = 40.dp, bottom = 8.dp))
                        Text(
                            "An agent shows here once it has something to do on one of your machines. Add a machine " +
                                "in Terminals, then set up Claude Code for it in Settings > Machines.",
                            color = Palette.Dim, style = MaterialTheme.typography.bodyMedium,
                        )
                    }
                }
            }
            listOf(Agent.NEEDS to "Needs you", Agent.WORKING to "Working", Agent.FINISHED to "Finished").forEach { (s, name) ->
                val group = rows.filter { it.agent.state == s }
                if (group.isEmpty()) return@forEach
                item(key = "head-$s") {
                    Text(name, color = Palette.Dim, style = MaterialTheme.typography.labelLarge,
                        modifier = Modifier.padding(start = 12.dp, top = 18.dp, bottom = 4.dp))
                }
                items(group, key = { it.key }) { row ->
                    Row(row, state.nowMillis, onOpen = { onOpen(row) }, onReply = { onReply(row) },
                        onAnswer = { ask, allow -> onAnswer(row, ask, allow) })
                }
            }
        }
    }
}

@Composable
private fun Row(
    row: AgentRow,
    nowMillis: Long,
    onOpen: () -> Unit,
    onReply: () -> Unit,
    onAnswer: (Ask, Boolean) -> Unit,
) {
    val agent = row.agent
    val ask = agent.ask.takeIf { row.canAnswer }
    Column(
        Modifier.fillMaxWidth()
            .then(if (ask != null) Modifier.background(Palette.Surface, RoundedCornerShape(12.dp)) else Modifier)
            .clickable(onClick = onOpen)
            .alpha(if (row.offline) 0.5f else 1f)
            .padding(horizontal = 12.dp, vertical = 10.dp)
            .testTag("agent-${agent.name}"),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(9.dp).background(stateColor(agent), CircleShape))
            Spacer(Modifier.width(9.dp))
            Text(agent.name, color = Palette.Text, style = MaterialTheme.typography.titleMedium,
                fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f))
            Spacer(Modifier.width(8.dp))
            Text(whenText(agent.at * 1000, nowMillis), color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
        }
        Text(summary(row), color = Palette.Dim, style = MaterialTheme.typography.bodyMedium,
            maxLines = 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(top = 2.dp))
        if (ask != null) {
            // What is allowed is seen where Allow is; a long one scrolls.
            AskDetail(ask, Palette.Bg, Modifier.padding(top = 8.dp).heightIn(max = 160.dp).verticalScroll(rememberScrollState()))
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.padding(top = 8.dp)) {
                AllowDeny { onAnswer(ask, it) }
                OutlinedButton(onClick = onReply) { Text("Reply", color = Palette.Text) }
            }
        }
    }
}

/** The command or file an agent asks about. */
@Composable
fun AskDetail(ask: Ask, background: Color, modifier: Modifier = Modifier) {
    if (ask.detail.isBlank()) return
    Text(ask.detail, color = Palette.Text, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall,
        modifier = Modifier.fillMaxWidth().then(modifier).background(background, RoundedCornerShape(8.dp)).padding(10.dp))
}

/** Allow and Deny, side by side in the caller's row. */
@Composable
fun AllowDeny(onAnswer: (Boolean) -> Unit) {
    Button(onClick = { onAnswer(true) },
        colors = ButtonDefaults.buttonColors(containerColor = Palette.Green, contentColor = Palette.Bg)) { Text("Allow") }
    OutlinedButton(onClick = { onAnswer(false) }) { Text("Deny", color = Palette.Text) }
}

/** The line under an agent's name: what it asks, else where it works, else what it said last. */
internal fun summary(row: AgentRow): String {
    val agent = row.agent
    val line = when {
        agent.ask != null -> agent.ask.title
        agent.state == Agent.WORKING -> place(row)
        else -> agent.last.ifBlank { place(row) }
    }
    return if (row.offline) "$line · ${row.on} is offline" else line
}

/** "Claude Code on asha-laptop". */
internal fun place(row: AgentRow): String =
    listOf(row.agent.agent, row.on).filter { it.isNotEmpty() }.joinToString(" on ")

internal fun stateColor(agent: Agent): Color = when {
    agent.state == Agent.WORKING -> Palette.Green
    agent.state != Agent.NEEDS -> Palette.Dim
    agent.level == "blocker" -> Palette.Red
    else -> Palette.Amber
}
