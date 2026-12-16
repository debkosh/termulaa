package com.debkosh.termulaa.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import com.debkosh.termulaa.AppGraph
import com.debkosh.termulaa.data.HooksInfo
import com.debkosh.termulaa.data.Machine
import com.debkosh.termulaa.net.MachinesResult
import com.debkosh.termulaa.net.MemdError
import com.debkosh.termulaa.net.Outcome
import kotlinx.coroutines.launch

/** The server, Claude Code on each machine, and how the machines are watched. */
@Composable
fun MachineSettings(
    serverUrl: String,
    pollMinutes: Int,
    offlineAlerts: Boolean,
    watchOn: Boolean,
    onPollMinutes: (Int) -> Unit,
    onOfflineAlerts: (Boolean) -> Unit,
    onWatch: (Boolean) -> Unit,
    onSignOut: () -> Unit,
    onNotificationSettings: () -> Unit,
) {
    SectionLabel("Server")
    Text(serverUrl, color = Palette.Text, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodyMedium)
    Text("To change the server, sign out and connect again.",
        color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
    TextButton(onClick = onSignOut) { Text("Sign out", color = Palette.Red) }

    SectionLabel("Claude Code")
    ClaudeCode()

    SectionLabel("Terminals")
    ToggleRow("Offline alerts", "Notify when a machine drops off", offlineAlerts, onOfflineAlerts)
    ToggleRow("Live watch", "Checks for new output every 45 seconds, with a notification while it is on", watchOn, onWatch)
    Text("Otherwise check every", color = Palette.Text, style = MaterialTheme.typography.bodyMedium,
        modifier = Modifier.padding(top = 10.dp))
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        listOf(15, 30, 60).forEach { m ->
            FilterChip(selected = pollMinutes == m, onClick = { onPollMinutes(m) }, label = { Text("$m min") })
        }
    }
    TextButton(onClick = onNotificationSettings) { Text("System notification settings", color = Palette.Green) }
}

/** Whether Claude Code on each connected machine says what its sessions do. */
@Composable
private fun ClaudeCode() {
    val client = AppGraph.get(LocalContext.current).client
    val scope = rememberCoroutineScope()
    var machines by remember { mutableStateOf<List<Pair<Machine, HooksInfo?>>?>(null) }
    var asking by remember { mutableStateOf<Machine?>(null) }
    var problem by remember { mutableStateOf<String?>(null) }
    suspend fun load() {
        val connected = (client.machines().valueOrNull() as? MachinesResult.Connected)?.machines.orEmpty()
        machines = connected.map { it to client.hooks(it.url.orEmpty()).valueOrNull() }
    }
    LaunchedEffect(Unit) { load() }

    if (machines?.isEmpty() == true) {
        Text("No machine is connected now.", color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
    }
    machines?.forEach { (machine, hooks) ->
        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth().padding(top = 6.dp)) {
            Column(Modifier.weight(1f)) {
                Text(machine.label, color = Palette.Text, style = MaterialTheme.typography.bodyMedium)
                Text(
                    when {
                        hooks == null -> "Update termulaa there to set it up from here"
                        hooks.installed -> "Its sessions show under Agents"
                        hooks.claude -> "Its sessions do not show under Agents yet"
                        else -> "No Claude Code there"
                    },
                    color = Palette.Dim, style = MaterialTheme.typography.bodySmall,
                )
            }
            if (hooks != null && hooks.claude && !hooks.installed) {
                TextButton(onClick = { asking = machine }) { Text("Set up", color = Palette.Green) }
            }
        }
    }
    problem?.let { Text(it, color = Palette.Amber, style = MaterialTheme.typography.bodySmall) }
    asking?.let { machine ->
        AlertDialog(
            onDismissRequest = { asking = null },
            title = { Text("Set up ${machine.label}?") },
            text = {
                Text("This adds hooks to Claude Code's settings there. Its sessions then show under Agents, where you " +
                    "can answer them. When one needs you and nobody answers at the computer for three minutes, this " +
                    "phone is told. To undo it, run termulaa notify uninstall there.")
            },
            confirmButton = {
                TextButton(onClick = {
                    asking = null
                    scope.launch {
                        problem = when (val out = client.installHooks(machine.url.orEmpty())) {
                            is Outcome.Ok -> null
                            is Outcome.Err -> (out.error as? MemdError.Said)?.reason ?: "Could not reach ${machine.label}."
                        }
                        load()
                    }
                }) { Text("Set up", color = Palette.Green) }
            },
            dismissButton = { TextButton(onClick = { asking = null }) { Text("Cancel", color = Palette.Dim) } },
        )
    }
}
