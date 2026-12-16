package com.debkosh.termulaa.ui

import android.Manifest
import android.app.AlarmManager
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.PowerManager
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.border
import android.speech.tts.TextToSpeech
import android.speech.tts.Voice
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Slider
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableFloatStateOf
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
import com.debkosh.termulaa.data.Machine
import com.debkosh.termulaa.data.HooksInfo
import com.debkosh.termulaa.net.MachinesResult
import com.debkosh.termulaa.net.MemdError
import com.debkosh.termulaa.net.Outcome
import com.debkosh.termulaa.push.PushCrypto
import com.debkosh.termulaa.push.PushMessage
import com.debkosh.termulaa.push.PushService
import com.debkosh.termulaa.push.PushStore
import com.debkosh.termulaa.push.PushWorker
import com.debkosh.termulaa.push.Speaker
import com.debkosh.termulaa.push.Wire
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.Locale
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody

/** Settings section for notifications from `termulaa notify` (docs/notify.md). */
@Composable
fun PushSettings() {
    // Bumped on resume and after each change, so the store and the system
    // settings (battery, alarms, permission) are read again.
    var tick by remember { mutableIntStateOf(0) }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { tick++ }
    val askNotifications = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { tick++ }
    key(tick) {
        PushSettingsBody(refresh = { tick++ }, askNotifications = {
            if (Build.VERSION.SDK_INT >= 33) askNotifications.launch(Manifest.permission.POST_NOTIFICATIONS)
        })
    }
}

@Composable
private fun PushSettingsBody(refresh: () -> Unit, askNotifications: () -> Unit) {
    val context = LocalContext.current
    val graph = AppGraph.get(context)
    val store = graph.pushStore
    val scope = rememberCoroutineScope()
    val state by PushService.state.collectAsState()
    var testResult by remember { mutableStateOf<String?>(null) }

    SectionLabel("Session notifications")

    if (!store.isSetUp || !store.enabled) {
        Text(
            "Get a notification when a terminal session finishes, needs your decision or is " +
                "blocked. It is spoken too when earphones are in. Messages are encrypted to a key " +
                "only this phone holds.",
            color = Palette.Dim, style = MaterialTheme.typography.bodySmall,
        )
        var problem by remember { mutableStateOf<String?>(null) }
        val on = {
            store.enabled = true
            askNotifications()
            PushWorker.schedule(context)
            PushService.start(context)
            refresh()
        }
        TextButton(onClick = {
            if (store.isSetUp && !store.onOwnServer) {
                on() // the address it was listening on before
            } else {
                scope.launch { problem = graph.listenOnOwnServer(); if (problem == null) on() }
            }
        }) { Text("Turn on", color = Palette.Green) }
        problem?.let {
            Text(it, color = Palette.Amber, style = MaterialTheme.typography.bodySmall)
            TextButton(onClick = { store.setUp(); on() }) { Text("Use ntfy.sh instead", color = Palette.Green) }
        }
        return
    }

    ToggleRow("Listening", PushService.describe(state), true) { on ->
        store.enabled = on
        if (!on) {
            PushService.stop(context)
            PushWorker.cancel(context)
        }
        refresh()
    }

    ServerAddress(store.endpoint!!, refresh)

    if (store.onOwnServer) Machines() else SetupLine(store.setupLine!!)
    TextButton(onClick = {
        testResult = "Sending…"
        scope.launch {
            testResult = sendTest(store.endpoint!!, store.publicKey!!)
        }
    }) { Text("Send a test", color = Palette.Green) }
    testResult?.let { Text(it, color = Palette.Dim, style = MaterialTheme.typography.bodySmall) }

    SectionLabel("Voice")
    ToggleRow("Speak finished updates", "Off: they are only shown", store.speakInfo) {
        store.speakInfo = it; voiceChanged(context); refresh()
    }
    ToggleRow("Speak decisions", "Never in Do Not Disturb or a call", store.speakDecision) {
        store.speakDecision = it; voiceChanged(context); refresh()
    }
    ToggleRow("Speak blockers", "Never in Do Not Disturb or a call", store.speakBlocker) {
        store.speakBlocker = it; voiceChanged(context); refresh()
    }

    VoiceSettings(refresh)

    SectionLabel("On screen")
    PopupSettings(refresh)

    SectionLabel("Keep it running")
    val pm = context.getSystemService(Context.POWER_SERVICE) as PowerManager
    if (!pm.isIgnoringBatteryOptimizations(context.packageName)) {
        Text(
            "Android may pause the connection to save battery, and notifications then arrive late.",
            color = Palette.Amber, style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(top = 8.dp),
        )
        TextButton(onClick = {
            open(context, Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                Uri.parse("package:${context.packageName}")))
        }) { Text("Let it run in the background", color = Palette.Green) }
    }
    if (Build.VERSION.SDK_INT >= 31 &&
        !(context.getSystemService(Context.ALARM_SERVICE) as AlarmManager).canScheduleExactAlarms()
    ) {
        TextButton(onClick = {
            open(context, Intent(Settings.ACTION_REQUEST_SCHEDULE_EXACT_ALARM,
                Uri.parse("package:${context.packageName}")))
        }) { Text("Allow reconnecting on time (alarms)", color = Palette.Green) }
    }
}

/** A phone that listens on an address of its own: each computer is told by hand. */
@Composable
private fun SetupLine(line: String) {
    val context = LocalContext.current
    val command = "termulaa notify setup \"$line\""
    var copied by remember { mutableStateOf(false) }
    Text("On each computer, run once:", color = Palette.Text, style = MaterialTheme.typography.bodyMedium,
        modifier = Modifier.padding(top = 8.dp))
    Text(
        command, color = Palette.Text, fontFamily = FontFamily.Monospace,
        style = MaterialTheme.typography.bodySmall,
        modifier = Modifier.fillMaxWidth().padding(top = 4.dp)
            .border(1.dp, Palette.Border, RoundedCornerShape(6.dp)).padding(10.dp),
    )
    TextButton(onClick = {
        val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
        cm.setPrimaryClip(ClipData.newPlainText("termulaa notify setup", command))
        copied = true
    }) { Text(if (copied) "Copied" else "Copy", color = Palette.Green) }
}

/** The connected machines, and whether Claude Code on each tells this phone. */
@Composable
private fun Machines() {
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

    Text("Your machines find this phone by themselves.", color = Palette.Text,
        style = MaterialTheme.typography.bodyMedium, modifier = Modifier.padding(top = 8.dp))
    if (machines?.isEmpty() == true) {
        Text("None is connected now.", color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
    }
    machines?.forEach { (machine, hooks) ->
        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth().padding(top = 6.dp)) {
            Column(Modifier.weight(1f)) {
                Text(machine.label, color = Palette.Text, style = MaterialTheme.typography.bodyMedium)
                Text(
                    when {
                        hooks == null -> "Update termulaa there to set it up from here"
                        hooks.installed -> "Claude Code tells you when it needs you"
                        hooks.claude -> "Claude Code does not tell you yet"
                        else -> "No Claude Code there; termulaa notify works"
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
                Text("This adds hooks to Claude Code's settings there. When a session finishes or needs you, and " +
                    "nobody answers at the computer for three minutes, this phone is told. Sessions may also run " +
                    "termulaa notify without asking. To undo it, run termulaa notify uninstall there.")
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

/** Voice, speed, volume and music behaviour, with a sample to hear the result. */
@Composable
private fun VoiceSettings(refresh: () -> Unit) {
    val context = LocalContext.current
    val graph = AppGraph.get(context)
    val store = graph.pushStore
    var voices by remember { mutableStateOf<List<Voice>>(emptyList()) }
    var picking by remember { mutableStateOf(false) }
    // A TextToSpeech instance only to list the voices; the Speaker makes its own per line.
    DisposableEffect(Unit) {
        var tts: TextToSpeech? = null
        tts = TextToSpeech(context.applicationContext) { status ->
            if (status == TextToSpeech.SUCCESS) {
                val lang = Locale.getDefault().language
                voices = (tts?.voices ?: emptySet())
                    .filter { it.locale.language == lang && !it.features.contains("notInstalled") }
                    .sortedWith(compareBy({ it.isNetworkConnectionRequired }, { -it.quality }, { it.name }))
            }
        }
        onDispose { tts?.shutdown() }
    }
    var rate by remember { mutableFloatStateOf(store.speechRate) }
    var volume by remember { mutableFloatStateOf(store.speechVolume) }

    Text("Voice", color = Palette.Text, style = MaterialTheme.typography.bodyMedium,
        modifier = Modifier.padding(top = 12.dp))
    Box {
        TextButton(onClick = { picking = true }) {
            Text(store.voice?.let { label(it, voices) } ?: "Phone's default voice", color = Palette.Green)
        }
        DropdownMenu(expanded = picking, onDismissRequest = { picking = false }) {
            DropdownMenuItem(text = { Text("Phone's default voice") }, onClick = {
                store.voice = null; picking = false; refresh()
            })
            voices.forEach { v ->
                DropdownMenuItem(text = { Text(label(v.name, voices)) }, onClick = {
                    store.voice = v.name; picking = false; refresh()
                    graph.speaker.say(Speaker.SAMPLE)
                })
            }
        }
    }
    Text("Speed ${"%.1f".format(rate)}×", color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
    Slider(value = rate, onValueChange = { rate = it }, valueRange = 0.6f..1.8f, steps = 11,
        onValueChangeFinished = { store.speechRate = rate })
    Text("Volume ${(volume * 100).toInt()}% of the media volume", color = Palette.Dim,
        style = MaterialTheme.typography.bodySmall)
    Slider(value = volume, onValueChange = { volume = it }, valueRange = 0.1f..1f,
        onValueChangeFinished = { store.speechVolume = volume })
    ToggleRow("Read the details too", "The whole message, not just the title. Shake to stop", store.speakBody) {
        store.speakBody = it; refresh()
    }
    ToggleRow("Speak on the phone speaker too", "When no earphones are in. Never in Do Not Disturb or a call",
        store.speakOnSpeaker) { store.speakOnSpeaker = it; refresh() }
    ToggleRow("Shake or turn face down to stop", "Silences the voice, like a ringing phone", store.gestureStop) {
        store.gestureStop = it; refresh()
    }
    ToggleRow("Pause music while speaking", "Off: music gets quieter under the voice", store.pauseMusic) {
        store.pauseMusic = it; refresh()
    }
    Row {
        TextButton(onClick = { graph.speaker.say(Speaker.SAMPLE) }) { Text("Play a sample", color = Palette.Green) }
        TextButton(onClick = { graph.speaker.stop() }) { Text("Stop", color = Palette.Dim) }
    }
    Text(
        "The sample plays on whatever is playing sound now. Notifications speak only into earphones.",
        color = Palette.Dim, style = MaterialTheme.typography.bodySmall,
    )
}

/** "en-in · 3" style labels: voice names are engine ids like en-in-x-ene-local. */
private fun label(name: String, voices: List<Voice>): String {
    val v = voices.firstOrNull { it.name == name } ?: return name
    val where = v.locale.displayCountry.ifBlank { v.locale.displayName }
    val net = if (v.isNetworkConnectionRequired) " · needs internet" else ""
    return "$where · ${v.name.substringAfter("-x-").substringBefore("-")}$net"
}

/** Keeps the listening notification's All / Important / None in step with the switches. */
private fun voiceChanged(context: Context) {
    val state = PushService.state.value
    if (state != PushService.State.OFF) {
        AppGraph.get(context).pushNotifier.updateListening(PushService.describe(state))
    }
}

@Composable
private fun ToggleRow(title: String, subtitle: String, checked: Boolean, onChange: (Boolean) -> Unit) {
    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth().padding(top = 6.dp)) {
        Column(Modifier.weight(1f)) {
            Text(title, color = Palette.Text, style = MaterialTheme.typography.bodyMedium)
            Text(subtitle, color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
        }
        Switch(checked = checked, onCheckedChange = onChange)
    }
}

private fun open(context: Context, intent: Intent) {
    try {
        context.startActivity(intent)
    } catch (_: Exception) {
    }
}

private val http = OkHttpClient()

/** Encrypts a test message to this phone's own key and posts it, like `termulaa notify`. */
private suspend fun sendTest(endpoint: String, publicKey: String): String = withContext(Dispatchers.IO) {
    try {
        val m = PushMessage(level = "decision", from = "termulaa", key = "test",
            title = "Test from this phone. Notifications work.")
        val body = PushCrypto.seal(publicKey, Wire.encode(m)).toRequestBody("text/plain".toMediaType())
        http.newCall(Request.Builder().url(endpoint).post(body).build()).execute().use {
            if (it.isSuccessful) "Sent. It should arrive in a moment." else "The server answered ${it.code}."
        }
    } catch (e: Exception) {
        "Could not send: ${e.message}"
    }
}

/**
 * Where the phone listens: shown by host, and changed to the paired server, or
 * to a pasted channel address (or another ntfy topic). The keys stay, so
 * each computer then only needs the new setup line.
 */
@Composable
private fun ServerAddress(endpoint: String, refresh: () -> Unit) {
    val context = LocalContext.current
    val graph = AppGraph.get(context)
    val store = graph.pushStore
    val scope = rememberCoroutineScope()
    var editing by remember { mutableStateOf(false) }
    var text by remember { mutableStateOf("") }
    var error by remember { mutableStateOf<String?>(null) }
    val host = endpoint.removePrefix("https://").substringBefore('/')

    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth().padding(top = 8.dp)) {
        Column(Modifier.weight(1f)) {
            Text("Server", color = Palette.Text, style = MaterialTheme.typography.bodyMedium)
            Text(host, color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
        }
        if (!editing) TextButton(onClick = { editing = true; text = ""; error = null }) {
            Text("Change", color = Palette.Green)
        }
    }
    if (!editing) return
    if (!store.onOwnServer) {
        TextButton(onClick = {
            scope.launch {
                error = graph.listenOnOwnServer()
                if (error == null) { editing = false; refresh() }
            }
        }) { Text("Use my server", color = Palette.Green) }
        Text("Your machines then find this phone by themselves. One that was set up by hand keeps sending to the " +
            "old address until you delete its notify.env.", color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
    }
    OutlinedTextField(
        value = text, onValueChange = { text = it; error = null }, singleLine = true,
        label = { Text("Channel address") },
        placeholder = { Text("https://termulaa.example.com/notify/…") },
        modifier = Modifier.fillMaxWidth(),
    )
    Text(
        "Or paste a channel's address from a server's Phone page. Each computer then needs " +
            "the setup command below run again.",
        color = error?.let { Palette.Amber } ?: Palette.Dim, style = MaterialTheme.typography.bodySmall,
    )
    error?.let { Text(it, color = Palette.Amber, style = MaterialTheme.typography.bodySmall) }
    Row {
        TextButton(onClick = {
            if (store.useAddress(text) == null) {
                error = "That is not an https address with a channel in it."
            } else {
                editing = false
                PushService.reconnect(context)
                refresh()
            }
        }) { Text("Use it", color = Palette.Green) }
        TextButton(onClick = { editing = false }) { Text("Cancel", color = Palette.Dim) }
    }
}

/**
 * The popup over other apps: which messages show (Off / Important / All, as
 * the voice's buttons), how long, the permission Android asks for, and a
 * sample.
 */
@Composable
private fun PopupSettings(refresh: () -> Unit) {
    val context = LocalContext.current
    val graph = AppGraph.get(context)
    val store = graph.pushStore
    val allowed = graph.popup.allowed()
    Text(
        "A card at the top of the screen, over whatever app is open, shows who sent a message " +
            "and what it says, so there is nothing to tap to read it.",
        color = Palette.Dim, style = MaterialTheme.typography.bodySmall,
    )
    Row(Modifier.padding(top = 6.dp)) {
        listOf(
            PushStore.PopupMode.OFF to "Off",
            PushStore.PopupMode.IMPORTANT to "Important",
            PushStore.PopupMode.ALL to "All",
        ).forEach { (mode, name) ->
            FilterChip(
                selected = store.popupMode == mode,
                onClick = {
                    store.popupMode = mode
                    if (mode != PushStore.PopupMode.OFF && !allowed) askOverlay(context)
                    refresh()
                },
                label = { Text(name) },
                modifier = Modifier.padding(end = 8.dp),
            )
        }
    }
    Text(
        when (store.popupMode) {
            PushStore.PopupMode.OFF -> "No popups."
            PushStore.PopupMode.IMPORTANT -> "Decisions and blockers pop up."
            PushStore.PopupMode.ALL -> "Every message pops up."
        },
        color = Palette.Dim, style = MaterialTheme.typography.bodySmall,
    )
    if (store.popupMode != PushStore.PopupMode.OFF && !allowed) {
        Text("Android needs your permission to show it over other apps.",
            color = Palette.Amber, style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(top = 6.dp))
        TextButton(onClick = { askOverlay(context) }) { Text("Allow display over other apps", color = Palette.Green) }
    }
    if (store.popupMode != PushStore.PopupMode.OFF) {
        var seconds by remember { mutableFloatStateOf(store.popupSeconds.toFloat()) }
        Text("Stays ${seconds.toInt()} seconds; decisions and blockers twice as long. Swipe it away sooner.",
            color = Palette.Dim, style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(top = 6.dp))
        Slider(value = seconds, onValueChange = { seconds = it }, valueRange = 3f..20f, steps = 16,
            onValueChangeFinished = { store.popupSeconds = seconds.toInt() })
        TextButton(onClick = {
            graph.popup.show(PushMessage(level = "decision", from = "[sample] popup",
                title = "This is how a message looks over your apps.",
                body = "Tap opens the session. Swipe sideways to dismiss."))
        }, enabled = allowed) { Text("Show a sample", color = if (allowed) Palette.Green else Palette.Dim) }
    }
}

private fun askOverlay(context: Context) {
    open(context, Intent(Settings.ACTION_MANAGE_OVERLAY_PERMISSION, Uri.parse("package:${context.packageName}")))
}
