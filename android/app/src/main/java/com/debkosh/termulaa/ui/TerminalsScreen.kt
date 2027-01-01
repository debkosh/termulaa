package com.debkosh.termulaa.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.debkosh.termulaa.core.Times
import com.debkosh.termulaa.data.MachineRow
import com.debkosh.termulaa.data.TabInfo

/** The Terminals tab: the machines, and the terminals open on each. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun TerminalsScreen(
    state: HomeUiState,
    onRefresh: () -> Unit = {},
    /** Opens a tab on a machine. */
    onOpen: (MachineRow, TabInfo) -> Unit = { _, _ -> },
    onNew: (MachineRow) -> Unit = {},
    onBrowser: (MachineRow) -> Unit = {},
    onScreen: (MachineRow) -> Unit = {},
    onMarkSeen: (String) -> Unit = {},
    onSetMuted: (String, Boolean) -> Unit = { _, _ -> },
    onForget: (String) -> Unit = {},
    onAdd: () -> Unit = {},
    onGoConnect: () -> Unit = {},
) {
    PullToRefreshBox(isRefreshing = state.refreshing, onRefresh = onRefresh, modifier = Modifier.fillMaxSize()) {
        LazyColumn(
            modifier = Modifier.fillMaxSize(),
            verticalArrangement = Arrangement.spacedBy(10.dp),
            contentPadding = PaddingValues(16.dp),
        ) {
            state.banner?.let { banner -> item(key = "banner") { BannerCard(banner, onGoConnect) } }
            items(state.rows, key = { it.id }) { row ->
                MachineCard(
                    row = row,
                    nowMillis = state.nowMillis,
                    onOpen = { onOpen(row, it) },
                    onNew = { onNew(row) },
                    onBrowser = { onBrowser(row) },
                    onScreen = { onScreen(row) },
                    onMarkSeen = { onMarkSeen(row.id) },
                    onSetMuted = { onSetMuted(row.id, it) },
                    onForget = { onForget(row.id) },
                )
            }
            if (state.banner == null && !state.loading) item(key = "add") { AddMachine(first = state.rows.isEmpty(), onAdd) }
        }
    }
}

@Composable
private fun AddMachine(first: Boolean, onAdd: () -> Unit) {
    Column(Modifier.fillMaxWidth().padding(vertical = 8.dp).testTag("add-machine")) {
        if (first) Text("No machines yet", color = Palette.Text, style = MaterialTheme.typography.titleMedium)
        Text("The server's page gives a command. Run it on the computer, and it shows here.",
            color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
        Button(onClick = onAdd, modifier = Modifier.padding(top = 8.dp)) { Text("Add a machine") }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun MachineCard(
    row: MachineRow,
    nowMillis: Long,
    onOpen: (TabInfo) -> Unit,
    onNew: () -> Unit,
    onBrowser: () -> Unit,
    onScreen: () -> Unit,
    onMarkSeen: () -> Unit,
    onSetMuted: (Boolean) -> Unit,
    onForget: () -> Unit,
) {
    Card(
        modifier = Modifier.fillMaxWidth().testTag("machine-${row.id}"),
        colors = CardDefaults.cardColors(containerColor = Palette.Surface),
        shape = RoundedCornerShape(12.dp),
    ) {
        Column(Modifier.padding(start = 14.dp, top = 6.dp, end = 2.dp, bottom = 12.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(row.label.ifBlank { "(unnamed)" }, color = if (row.online) Palette.Text else Palette.Dim,
                        style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                    Text(metaLine(row, nowMillis), color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
                }
                if (row.unseen) {
                    Text("new output", color = Palette.Amber, style = MaterialTheme.typography.labelSmall,
                        modifier = Modifier.testTag("unseen-${row.id}"))
                }
                MachineMenu(row, onMarkSeen, onSetMuted, onForget)
            }
            if (row.online) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    row.tabs.orEmpty().forEach { tab ->
                        OutlinedButton(onClick = { onOpen(tab) }, shape = RoundedCornerShape(10.dp),
                            contentPadding = PaddingValues(horizontal = 14.dp)) {
                            Text(tab.name.ifBlank { "Terminal" }, color = Palette.Text, maxLines = 1,
                                overflow = TextOverflow.Ellipsis, modifier = Modifier.widthIn(max = 220.dp))
                        }
                    }
                    TextButton(onClick = onNew) { Text("New terminal", color = Palette.Green) }
                    if (row.browser) TextButton(onClick = onBrowser) { Text("Browser", color = Palette.Green) }
                    if (row.screen) TextButton(onClick = onScreen) { Text("Screen", color = Palette.Green) }
                }
            }
        }
    }
}

@Composable
private fun MachineMenu(
    row: MachineRow,
    onMarkSeen: () -> Unit,
    onSetMuted: (Boolean) -> Unit,
    onForget: () -> Unit,
) {
    var open by remember { mutableStateOf(false) }
    Box {
        IconButton(onClick = { open = true }, modifier = Modifier.testTag("card-menu-${row.id}")) {
            Icon(Icons.Default.MoreVert, contentDescription = "Machine menu", tint = Palette.Dim)
        }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            DropdownMenuItem(
                text = { Text(if (row.notifyEnabled) "Mute notifications" else "Unmute notifications") },
                onClick = { open = false; onSetMuted(row.notifyEnabled) },
            )
            DropdownMenuItem(text = { Text("Mark seen") }, onClick = { open = false; onMarkSeen() })
            DropdownMenuItem(
                text = { Text("Forget machine", color = Palette.Red) },
                onClick = { open = false; onForget() },
            )
        }
    }
}

/** "3 terminals · output 5m ago" or "offline, last seen 2h ago". */
fun metaLine(row: MachineRow, nowMillis: Long): String {
    if (!row.online) {
        return row.offlineSince?.let { "offline, last seen ${Times.relative(it, nowMillis)}" } ?: "offline"
    }
    val parts = ArrayList<String>(2)
    row.tabs?.let { parts.add(if (it.size == 1) "1 terminal" else "${it.size} terminals") }
    when {
        row.outputUnknown -> parts.add("activity unavailable: update termulaa on this machine")
        row.lastOutput != null -> parts.add("output ${Times.relative(row.lastOutput, nowMillis)}")
    }
    return if (parts.isEmpty()) "online" else parts.joinToString(" · ")
}
