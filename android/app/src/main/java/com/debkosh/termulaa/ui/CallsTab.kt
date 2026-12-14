package com.debkosh.termulaa.ui

import android.Manifest
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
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
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Call
import androidx.compose.material.icons.automirrored.filled.CallMade
import androidx.compose.material.icons.automirrored.filled.CallMissed
import androidx.compose.material.icons.automirrored.filled.CallReceived
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Slider
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.core.net.toUri
import com.debkosh.termulaa.AppGraph
import com.debkosh.termulaa.push.Avatar
import com.debkosh.termulaa.push.History
import com.debkosh.termulaa.push.HistoryEntry
import com.debkosh.termulaa.push.PushStore.Availability
import com.debkosh.termulaa.speech.PhoneWhisper
import com.debkosh.termulaa.speech.Recognition
import com.debkosh.termulaa.speech.RecordingEar
import com.debkosh.termulaa.speech.Vocabulary

/**
 * The Calls tab: whether he takes calls now, which messages ring, the call
 * log, and every session he can call.
 */
@Composable
fun CallsTab(nowMillis: Long, onCall: (String) -> Unit) {
    val context = LocalContext.current
    val graph = AppGraph.get(context)
    val store = graph.pushStore
    val entries by graph.pushHistory.entries.collectAsState()
    var tick by remember { mutableIntStateOf(0) }
    val refresh = { tick++ }
    val mic = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { refresh() }
    val calls = entries.filter { it.kind == HistoryEntry.CALL }
    val reachable = History.conversations(entries).filter { it.address != null }

    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(vertical = 8.dp)) {
        item(key = "availability $tick") {
            Card(
                colors = CardDefaults.cardColors(containerColor = Palette.Surface),
                shape = RoundedCornerShape(12.dp),
                modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp),
            ) {
                Column(Modifier.padding(14.dp)) {
                    Text("Your availability", color = Palette.Text, style = MaterialTheme.typography.titleSmall)
                    Text(
                        when (store.availability) {
                            Availability.OFF -> "Sessions' messages stay notifications."
                            Availability.RING -> "Messages you chose ring as calls; you pick up."
                            Availability.CONNECT -> "Messages you chose connect by themselves."
                        },
                        color = Palette.Dim, style = MaterialTheme.typography.bodySmall,
                    )
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.padding(top = 8.dp)) {
                        listOf(Availability.OFF to "Not available", Availability.RING to "Ring",
                            Availability.CONNECT to "Connect").forEach { (a, label) ->
                            FilterChip(
                                selected = store.availability == a,
                                onClick = { store.availability = a; refresh() },
                                label = { Text(label) },
                                colors = FilterChipDefaults.filterChipColors(selectedContainerColor = Palette.Green,
                                    selectedLabelColor = Palette.Bg),
                                modifier = Modifier.testTag("availability-${a.name}"),
                            )
                        }
                    }
                    if (store.availability != Availability.OFF) {
                        Text("Ring for", color = Palette.Dim, style = MaterialTheme.typography.labelSmall,
                            modifier = Modifier.padding(top = 10.dp))
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            LevelChip("Blockers", store.callBlocker) { store.callBlocker = it; refresh() }
                            LevelChip("Decisions", store.callDecision) { store.callDecision = it; refresh() }
                            LevelChip("Updates", store.callInfo) { store.callInfo = it; refresh() }
                        }
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            LevelChip("Only with earphones", !store.callAlways) { store.callAlways = !it; refresh() }
                        }
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            LevelChip("Read back what was sent", store.callNarrate) { store.callNarrate = it; refresh() }
                        }
                        Missing(context, graph.calls.canListen(), onMic = { mic.launch(Manifest.permission.RECORD_AUDIO) })
                    }
                }
            }
        }
        item(key = "recognition") {
            RecognitionCard(reachable.firstOrNull()?.address?.machine)
        }
        item(key = "log-head") { Head(if (calls.isEmpty()) "No calls yet" else "Recent") }
        items(calls.take(30), key = { it.id }) { e ->
            CallRow(e, nowMillis, reachable.any { it.sender == e.sender }) { onCall(e.sender) }
        }
        item(key = "people-head") { Head("Call a session") }
        if (reachable.isEmpty()) {
            item(key = "people-none") {
                Text("Sessions appear here once they send you a notification from 0.9 on.", color = Palette.Dim,
                    style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(horizontal = 16.dp))
            }
        } else {
            items(reachable, key = { "p:" + it.sender }) { c ->
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    modifier = Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 6.dp, bottom = 6.dp),
                ) {
                    Avatar(c.sender, 40)
                    Spacer(Modifier.width(12.dp))
                    Column(Modifier.weight(1f)) {
                        Text(Avatar.name(c.sender), color = Palette.Text, style = MaterialTheme.typography.bodyLarge)
                        Text(Avatar.project(c.sender).ifEmpty { c.address!!.machine }, color = Palette.Dim,
                            style = MaterialTheme.typography.labelSmall)
                    }
                    IconButton(onClick = { onCall(c.sender) }, modifier = Modifier.testTag("call:${c.sender}")) {
                        Icon(Icons.Default.Call, "Call", tint = Palette.Green)
                    }
                }
            }
        }
    }
}

@Composable
private fun Missing(context: Context, micOk: Boolean, onMic: () -> Unit) {
    val nm = context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
    val fullScreenOk = Build.VERSION.SDK_INT < 34 || nm.canUseFullScreenIntent()
    if (!micOk) {
        Text("Calls need the microphone, to hear you.", color = Palette.Amber,
            style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(top = 10.dp))
        TextButton(onClick = onMic) { Text("Allow the microphone", color = Palette.Green) }
    }
    if (!fullScreenOk) {
        Text("Allow full-screen calls, so a call shows on the lock screen.", color = Palette.Amber,
            style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(top = 10.dp))
        TextButton(onClick = {
            context.startActivity(Intent(Settings.ACTION_MANAGE_APP_USE_FULL_SCREEN_INTENT,
                "package:${context.packageName}".toUri()).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        }) { Text("Allow full-screen calls", color = Palette.Green) }
    }
}

@Composable
private fun LevelChip(label: String, on: Boolean, set: (Boolean) -> Unit) {
    FilterChip(
        selected = on, onClick = { set(!on) }, label = { Text(label) },
        colors = FilterChipDefaults.filterChipColors(selectedContainerColor = Palette.Border,
            selectedLabelColor = Palette.Text),
    )
}

@Composable
private fun Head(text: String) {
    Text(text, color = Palette.Dim, style = MaterialTheme.typography.labelSmall,
        modifier = Modifier.padding(start = 16.dp, top = 12.dp, bottom = 4.dp))
}

@Composable
private fun CallRow(e: HistoryEntry, nowMillis: Long, canCall: Boolean, onCall: () -> Unit) {
    val missed = e.title.startsWith("Missed") || e.title.startsWith("Declined")
    Row(
        verticalAlignment = Alignment.CenterVertically,
        modifier = Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 6.dp, bottom = 6.dp),
    ) {
        Avatar(e.sender, 40)
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(Avatar.name(e.sender), color = if (missed) Palette.Red else Palette.Text,
                style = MaterialTheme.typography.bodyLarge)
            Row(verticalAlignment = Alignment.CenterVertically) {
                Icon(
                    when {
                        missed -> Icons.AutoMirrored.Filled.CallMissed
                        e.title.startsWith("Outgoing") -> Icons.AutoMirrored.Filled.CallMade
                        else -> Icons.AutoMirrored.Filled.CallReceived
                    },
                    contentDescription = null, tint = if (missed) Palette.Red else Palette.Green,
                    modifier = Modifier.size(14.dp),
                )
                Spacer(Modifier.width(4.dp))
                Text("${e.title} · ${whenText(e.at * 1000, nowMillis)}", color = Palette.Dim,
                    style = MaterialTheme.typography.labelSmall)
            }
        }
        if (canCall) {
            IconButton(onClick = onCall) { Icon(Icons.Default.Call, "Call back", tint = Palette.Green) }
        }
    }
    HorizontalDivider(color = Palette.Border, modifier = Modifier.padding(start = 68.dp))
}

@Composable
fun Avatar(sender: String, size: Int) {
    val bitmap = remember(sender) { Avatar.bitmap(sender, size * 3).asImageBitmap() }
    Image(bitmap, contentDescription = null, modifier = Modifier.size(size.dp))
}

/**
 * Who turns his voice into text in a call, the pause that ends a sentence,
 * and a test that shows what each engine heard.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun RecognitionCard(machine: String?) {
    val context = LocalContext.current
    val graph = AppGraph.get(context)
    val store = graph.pushStore
    val whisper = graph.ears.phoneWhisper
    val model by whisper.state.collectAsState()
    val test by graph.recognitionTest.status.collectAsState()
    var chosen by remember { mutableStateOf(store.recognition) }
    var hasKey by remember { mutableStateOf(store.googleSpeechKey != null) }

    Card(
        colors = CardDefaults.cardColors(containerColor = Palette.Surface),
        shape = RoundedCornerShape(12.dp),
        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp),
    ) {
        Column(Modifier.padding(14.dp)) {
            Text("Recognition", color = Palette.Text, style = MaterialTheme.typography.titleSmall)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.padding(top = 4.dp)) {
                Recognition.entries.forEach { r ->
                    FilterChip(
                        selected = chosen == r,
                        onClick = {
                            store.recognition = r
                            chosen = r
                            if (r == Recognition.WHISPER_PHONE) whisper.fetch()
                        },
                        label = { Text(r.label) },
                        colors = FilterChipDefaults.filterChipColors(selectedContainerColor = Palette.Green,
                            selectedLabelColor = Palette.Bg),
                        modifier = Modifier.testTag("recognition-${r.name}"),
                    )
                }
            }
            Text(chosen.about, color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
            when (chosen) {
                Recognition.WHISPER_PHONE -> {
                    val (line, color) = when (val m = model) {
                        PhoneWhisper.State.Ready -> "The model is on the phone." to Palette.Dim
                        is PhoneWhisper.State.Downloading -> "Downloading the model: ${m.percent}% of 160 MB." to Palette.Amber
                        is PhoneWhisper.State.Failed -> "The download failed: ${m.why}. Calls use Android online meanwhile." to Palette.Red
                        PhoneWhisper.State.Missing -> "The model (160 MB) is not downloaded; calls use Android online meanwhile." to Palette.Amber
                    }
                    Text(line, color = color, style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(top = 6.dp))
                    if (model is PhoneWhisper.State.Missing || model is PhoneWhisper.State.Failed) {
                        TextButton(onClick = { whisper.fetch() }) { Text("Download", color = Palette.Green) }
                    }
                }
                Recognition.WHISPER_MAC -> Text(
                    "Set up once on each Mac: termulaa speech setup. Its words are in ~/.termulaa/vocabulary.txt there.",
                    color = Palette.Dim, style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(top = 6.dp),
                )
                Recognition.GOOGLE_CLOUD -> {
                    if (hasKey) {
                        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(top = 6.dp)) {
                            Text("API key saved.", color = Palette.Dim, style = MaterialTheme.typography.bodySmall,
                                modifier = Modifier.weight(1f))
                            TextButton(onClick = { store.googleSpeechKey = null; hasKey = false }) {
                                Text("Remove", color = Palette.Red)
                            }
                        }
                    } else {
                        var key by remember { mutableStateOf("") }
                        OutlinedTextField(
                            value = key, onValueChange = { key = it }, singleLine = true,
                            label = { Text("Google Cloud API key") },
                            visualTransformation = PasswordVisualTransformation(),
                            modifier = Modifier.fillMaxWidth().padding(top = 6.dp).testTag("google-key"),
                        )
                        TextButton(enabled = key.isNotBlank(), onClick = {
                            store.googleSpeechKey = key
                            key = ""
                            hasKey = true
                        }) { Text("Save key", color = Palette.Green) }
                    }
                    var words by remember { mutableStateOf(store.vocabulary.joinToString("\n")) }
                    OutlinedTextField(
                        value = words, onValueChange = { words = it },
                        label = { Text("Words to expect, one per line") },
                        minLines = 3, maxLines = 8,
                        modifier = Modifier.fillMaxWidth().padding(top = 6.dp),
                    )
                    TextButton(onClick = {
                        store.vocabulary = Vocabulary.parse(words)
                        words = store.vocabulary.joinToString("\n")
                    }) { Text("Save words", color = Palette.Green) }
                }
                else -> {}
            }
            var pause by remember { mutableFloatStateOf(store.callPauseMillis / 1000f) }
            Text("Pause before sending: ${"%.1f".format(pause)} s", color = Palette.Dim,
                style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(top = 8.dp))
            Slider(value = pause, onValueChange = { pause = it }, valueRange = 1.5f..4f, steps = 4,
                onValueChangeFinished = { store.callPauseMillis = (pause * 1000).toInt() })
            Row(verticalAlignment = Alignment.CenterVertically) {
                TextButton(
                    enabled = graph.calls.canListen() && !graph.calls.inCall,
                    onClick = { if (test.running) graph.recognitionTest.stop() else graph.recognitionTest.start(chosen, machine) },
                    modifier = Modifier.testTag("recognition-test"),
                ) { Text(if (test.running) "Stop" else "Test recognition", color = Palette.Green) }
                if (test.doing.isNotEmpty()) {
                    Text(test.doing, color = Palette.Amber, style = MaterialTheme.typography.bodySmall)
                }
            }
            if (test.level != null || test.loudest != null) {
                // What the microphone gives: speech should reach about -45 dB; -100 is silence.
                Text(
                    "Microphone: ${test.level?.let { "%.0f dB now, ".format(it) } ?: ""}loudest ${"%.0f".format(test.loudest ?: -100.0)} dB",
                    color = Palette.Dim, style = MaterialTheme.typography.bodySmall,
                    modifier = Modifier.padding(top = 2.dp).testTag("mic-level"),
                )
            }
            val last = RecordingEar.lastSentence(context)
            if (!test.running && last.exists()) {
                TextButton(onClick = {
                    try {
                        android.media.MediaPlayer().apply {
                            setDataSource(last.path)
                            setOnCompletionListener { it.release() }
                            prepare()
                            start()
                        }
                    } catch (_: Exception) {
                    }
                }, modifier = Modifier.testTag("play-last")) { Text("Play the last sentence heard", color = Palette.Green) }
            }
            test.lines.forEach { l ->
                Text(
                    "${l.engine}${l.millis?.let { " (${"%.1f".format(it / 1000f)} s)" } ?: ""}: ${l.text}",
                    color = Palette.Text, style = MaterialTheme.typography.bodySmall,
                    modifier = Modifier.padding(top = 2.dp),
                )
            }
        }
    }
}
