package com.debkosh.termulaa.ui

import android.Manifest
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Slider
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.core.net.toUri
import com.debkosh.termulaa.AppGraph
import com.debkosh.termulaa.push.PushStore
import com.debkosh.termulaa.push.PushStore.Availability
import com.debkosh.termulaa.speech.PhoneWhisper
import com.debkosh.termulaa.speech.Recognition
import com.debkosh.termulaa.speech.RecordingEar
import com.debkosh.termulaa.speech.Vocabulary

/** Settings for calls (docs/call.md): whether they come, for what, and who hears him. */
@Composable
fun CallSettings() {
    val context = LocalContext.current
    val graph = AppGraph.get(context)
    val entries by graph.pushHistory.entries.collectAsState()
    var tick by remember { mutableIntStateOf(0) }
    val refresh: () -> Unit = { tick++ }
    val mic = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { refresh() }
    key(tick) {
        AvailabilityChoice(graph.pushStore, refresh)
        if (graph.pushStore.availability != Availability.OFF) {
            Missing(context, graph.calls.canListen(), onMic = { mic.launch(Manifest.permission.RECORD_AUDIO) })
        }
    }
    RecognitionChoice(entries.firstNotNullOfOrNull { it.address }?.machine)
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun AvailabilityChoice(store: PushStore, refresh: () -> Unit) {
    SectionLabel("Your availability")
    Text(
        when (store.availability) {
            Availability.OFF -> "Agents' messages stay notifications."
            Availability.RING -> "Messages you chose ring as calls; you pick up."
            Availability.CONNECT -> "Messages you chose connect by themselves."
        },
        color = Palette.Dim, style = MaterialTheme.typography.bodySmall,
    )
    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.padding(top = 4.dp)) {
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
    if (store.availability == Availability.OFF) return
    SectionLabel("Ring for")
    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        LevelChip("Blockers", store.callBlocker) { store.callBlocker = it; refresh() }
        LevelChip("Decisions", store.callDecision) { store.callDecision = it; refresh() }
        LevelChip("Updates", store.callInfo) { store.callInfo = it; refresh() }
        LevelChip("Only with earphones", !store.callAlways) { store.callAlways = !it; refresh() }
        LevelChip("Read back what was sent", store.callNarrate) { store.callNarrate = it; refresh() }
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

/**
 * Who turns his voice into text in a call, the pause that ends a sentence,
 * and a test that shows what each engine heard.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun RecognitionChoice(machine: String?) {
    val context = LocalContext.current
    val graph = AppGraph.get(context)
    val store = graph.pushStore
    val whisper = graph.ears.phoneWhisper
    val model by whisper.state.collectAsState()
    val test by graph.recognitionTest.status.collectAsState()
    var chosen by remember { mutableStateOf(store.recognition) }
    var hasKey by remember { mutableStateOf(store.googleSpeechKey != null) }

    SectionLabel("Recognition")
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
