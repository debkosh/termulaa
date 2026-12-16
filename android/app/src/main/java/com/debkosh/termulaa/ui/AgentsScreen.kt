package com.debkosh.termulaa.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.debkosh.termulaa.data.Agent
import com.debkosh.termulaa.data.AgentRow

/** The Agents tab: every agent on every machine, those that need an answer first. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AgentsScreen(
    rows: List<AgentRow>,
    state: HomeUiState,
    onRefresh: () -> Unit = {},
    onOpen: (AgentRow) -> Unit = {},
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
                            "An agent shows here once it has something to tell you. Add a machine " +
                                "in Terminals, then set up Claude Code for it in Settings > Machines.",
                            color = Palette.Dim, style = MaterialTheme.typography.bodyMedium,
                        )
                    }
                }
            }
            val (needs, earlier) = rows.partition { it.agent.state == Agent.NEEDS }
            listOf("Needs you" to needs, "Earlier" to earlier).forEach { (name, group) ->
                if (group.isEmpty()) return@forEach
                item(key = "head-$name") {
                    Text(name, color = Palette.Dim, style = MaterialTheme.typography.labelLarge,
                        modifier = Modifier.padding(start = 12.dp, top = 18.dp, bottom = 4.dp))
                }
                items(group, key = { it.key }) { row -> Row(row, state.nowMillis) { onOpen(row) } }
            }
        }
    }
}

@Composable
private fun Row(row: AgentRow, nowMillis: Long, onOpen: () -> Unit) {
    val agent = row.agent
    Column(
        Modifier.fillMaxWidth()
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
    }
}

/** The line under an agent's name: what it said last. */
internal fun summary(row: AgentRow): String =
    if (row.offline) "${row.agent.last} · ${row.on} is offline" else row.agent.last

internal fun stateColor(agent: Agent): Color = when {
    agent.state != Agent.NEEDS -> Palette.Dim
    agent.level == "blocker" -> Palette.Red
    else -> Palette.Amber
}
