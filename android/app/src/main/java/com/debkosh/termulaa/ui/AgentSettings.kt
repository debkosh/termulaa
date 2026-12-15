package com.debkosh.termulaa.ui

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.PowerManager
import android.provider.Settings
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import com.debkosh.termulaa.AppGraph
import com.debkosh.termulaa.agent.Agent
import com.debkosh.termulaa.agent.AgentService
import com.debkosh.termulaa.agent.AgentWorker
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** Settings for this phone as a termulaa machine (docs/phone-agent.md). */
@Composable
fun AgentSettings() {
    var tick by remember { mutableIntStateOf(0) }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { tick++ }
    key(tick) { AgentSettingsBody(refresh = { tick++ }) }
}

@Composable
private fun AgentSettingsBody(refresh: () -> Unit) {
    val context = LocalContext.current
    val agent = remember { Agent(context) }
    val state by AgentService.state.collectAsState()

    SectionLabel("This phone as a machine")
    Text(
        "Sessions on your computers can run commands here (termulaa exec), for example to reach devices on your home network.",
        color = Palette.Dim, style = MaterialTheme.typography.bodySmall,
    )

    if (!agent.isPaired) {
        PairForm(agent, refresh)
        return
    }

    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth().padding(top = 12.dp)) {
        Column(Modifier.weight(1f)) {
            Text("Reachable as ${agent.label}", color = Palette.Text, style = MaterialTheme.typography.bodyMedium)
            Text(if (agent.enabled) state else "Off", color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
        }
        Switch(checked = agent.enabled, onCheckedChange = { on ->
            agent.enabled = on
            if (on) {
                askBatteryExemption(context)
                AgentService.start(context)
                AgentWorker.schedule(context)
            } else {
                AgentService.stop(context)
            }
            refresh()
        })
    }

    Text(
        "Need a tool such as curl or jq? A session can run: pkg install curl",
        color = Palette.Dim, style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(top = 8.dp),
    )

    SectionLabel("Keep it running")
    val pm = context.getSystemService(Context.POWER_SERVICE) as PowerManager
    if (!pm.isIgnoringBatteryOptimizations(context.packageName)) {
        Text(
            "Android may freeze the connection when the screen is off.",
            color = Palette.Amber, style = MaterialTheme.typography.bodySmall,
        )
        TextButton(onClick = { askBatteryExemption(context) }) { Text("Let it run in the background", color = Palette.Green) }
    } else {
        Text(
            "Runs in the background, starts at boot, and holds the CPU and Wi-Fi awake while on.",
            color = Palette.Dim, style = MaterialTheme.typography.bodySmall,
        )
    }
    if (Build.VERSION.SDK_INT >= 31) {
        Text(
            "If it keeps restarting, Android may be killing child processes: turn on Developer options > " +
                "Disable child process restrictions, or see dontkillmyapp.com for your phone.",
            color = Palette.Dim, style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(top = 8.dp),
        )
    }

    val tail = remember(state) { agent.tail() }
    if (tail.isNotBlank()) {
        SectionLabel("Log")
        Text(tail, color = Palette.Dim, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall)
    }

    SettingsDivider()
    TextButton(onClick = {
        AgentService.stop(context)
        agent.unpair()
        refresh()
    }) { Text("Unpair this phone", color = Palette.Red) }
}

@Composable
private fun PairForm(agent: Agent, refresh: () -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var label by remember { mutableStateOf(agent.label) }
    var code by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val server = AppGraph.get(context).currentBase()

    Text(
        "On the server's Machines page, tap Add a machine, then enter the code from its command here.",
        color = Palette.Text, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.padding(top = 12.dp),
    )
    OutlinedTextField(
        value = label, onValueChange = { label = it.trim() }, singleLine = true,
        label = { Text("Machine name") }, modifier = Modifier.fillMaxWidth().padding(top = 8.dp),
    )
    OutlinedTextField(
        value = code, onValueChange = { code = it }, singleLine = true,
        label = { Text("Pairing code") }, modifier = Modifier.fillMaxWidth().padding(top = 8.dp),
    )
    error?.let { Text(it, color = Palette.Red, style = MaterialTheme.typography.bodySmall) }
    TextButton(
        enabled = !busy && server != null && code.isNotBlank() && label.isNotBlank(),
        onClick = {
            busy = true
            error = null
            scope.launch {
                val err = withContext(Dispatchers.IO) { agent.pair(server!!, code, label) }
                busy = false
                if (err != null) {
                    error = err
                } else {
                    agent.enabled = true
                    askBatteryExemption(context)
                    AgentService.start(context)
                    AgentWorker.schedule(context)
                    refresh()
                }
            }
        },
    ) { Text(if (busy) "Pairing…" else "Pair", color = Palette.Green) }
}

private fun askBatteryExemption(context: Context) {
    val pm = context.getSystemService(Context.POWER_SERVICE) as PowerManager
    if (pm.isIgnoringBatteryOptimizations(context.packageName)) return
    try {
        context.startActivity(
            Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.parse("package:${context.packageName}"))
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        )
    } catch (_: Exception) {
    }
}
