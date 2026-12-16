package com.debkosh.termulaa.ui

import android.Manifest
import android.content.Intent
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material.icons.filled.Call
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import com.debkosh.termulaa.AppGraph
import com.debkosh.termulaa.call.CallActivity
import com.debkosh.termulaa.data.Agent
import com.debkosh.termulaa.data.AgentMessage
import com.debkosh.termulaa.data.AgentRow
import com.debkosh.termulaa.data.Ask
import com.debkosh.termulaa.data.agentRow
import com.debkosh.termulaa.push.HistoryEntry
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.text.DateFormat
import java.util.Date

private const val READ_MILLIS = 3_000L

/**
 * One agent: what was said, and a way to answer. [key] is its row's, or the
 * sender of a tapped notification.
 */
@Composable
fun AgentScreen(key: String, replying: Boolean, onBack: () -> Unit, onTerminal: (machineId: String, pane: String) -> Unit) {
    val context = LocalContext.current
    val graph = AppGraph.get(context)
    val machines by graph.agents.machines.collectAsState()
    val entries by graph.pushHistory.entries.collectAsState()
    val found = remember(key, machines, entries) { agentRow(key, machines, entries) }
    // Once its session ends the machine no longer lists it; what was said stays on the screen.
    var last by remember(key) { mutableStateOf<AgentRow?>(null) }
    if (found != null) last = found
    val row = found ?: last?.copy(ended = true)

    val lifecycle = LocalLifecycleOwner.current.lifecycle
    LaunchedEffect(key) {
        lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            var reads = 0
            while (true) {
                if (reads++ % 5 == 0) graph.repository.refresh() // who is connected, and what is listed
                agentRow(key, graph.agents.machines.value, graph.pushHistory.entries.value)
                    ?.let { r -> r.machine?.let { graph.agents.open(it.id, r.agent.id) } }
                delay(READ_MILLIS)
            }
        }
    }

    val scope = rememberCoroutineScope()
    var draft by rememberSaveable(key) { mutableStateOf("") }
    var problem by remember(key) { mutableStateOf<String?>(null) }
    var busy by remember(key) { mutableStateOf(false) }
    // What was just sent, shown until its machine lists something newer from him.
    var sent by remember(key) { mutableStateOf<AgentMessage?>(null) }
    var before by remember(key) { mutableStateOf<String?>(null) }

    if (row == null) {
        Column(Modifier.fillMaxSize().statusBarsPadding()) {
            IconButton(onClick = onBack) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Back", tint = Palette.Dim) }
            Text("This agent has ended.", color = Palette.Dim, modifier = Modifier.padding(24.dp))
        }
        return
    }

    val call = {
        problem = graph.calls.call(row.agent.name, row.address)
        if (problem == null) context.startActivity(Intent(context, CallActivity::class.java))
    }
    val askMic = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { ok ->
        if (ok) call() else problem = "A call needs the microphone."
    }

    AgentThread(
        row = row, nowMillis = System.currentTimeMillis(), draft = draft, problem = problem, busy = busy,
        sent = sent.takeIf { row.agent.lastFromHim == before }, replying = replying,
        onDraft = { draft = it; problem = null },
        onSend = {
            val text = draft.trim()
            busy = true
            scope.launch {
                val error = graph.replier.send(row.address, "[phone] $text")
                busy = false
                if (error != null) {
                    problem = "Not sent: $error."
                    return@launch
                }
                draft = ""
                val now = System.currentTimeMillis()
                if (row.machine != null) {
                    before = row.agent.lastFromHim
                    sent = AgentMessage("sent", now / 1000, "you", title = text)
                } else {
                    graph.pushHistory.add(HistoryEntry(id = "mine-$now", at = now / 1000, level = "info",
                        from = row.agent.name, title = text, kind = HistoryEntry.MINE))
                }
            }
        },
        onAnswer = { ask, allow ->
            busy = true
            scope.launch {
                problem = graph.agents.answer(row, ask, allow)
                busy = false
            }
        },
        onCall = { if (graph.calls.canListen()) call() else askMic.launch(Manifest.permission.RECORD_AUDIO) },
        onTerminal = { row.machine?.let { onTerminal(it.id, row.agent.pane) } },
        onLink = { openUrl(context, row.agent.link) },
        onRemove = { graph.pushHistory.clear(row.agent.name); onBack() },
        onBack = onBack,
    )
}

private val Agent.lastFromHim: String? get() = messages.lastOrNull { it.mine }?.id

@Composable
fun AgentThread(
    row: AgentRow,
    nowMillis: Long,
    draft: String = "",
    problem: String? = null,
    busy: Boolean = false,
    sent: AgentMessage? = null,
    replying: Boolean = false,
    onDraft: (String) -> Unit = {},
    onSend: () -> Unit = {},
    onAnswer: (Ask, Boolean) -> Unit = { _, _ -> },
    onCall: () -> Unit = {},
    onTerminal: () -> Unit = {},
    onLink: () -> Unit = {},
    onRemove: () -> Unit = {},
    onBack: () -> Unit = {},
) {
    val agent = row.agent
    val lines = remember(agent.messages, row.calls, sent) { threadLines(agent, row.calls, sent) }
    Column(Modifier.fillMaxSize().background(Palette.Bg).statusBarsPadding().navigationBarsPadding().imePadding()) {
        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth().padding(top = 6.dp, end = 4.dp)) {
            IconButton(onClick = onBack) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Back", tint = Palette.Dim) }
            Column(Modifier.weight(1f)) {
                Text(agent.name, color = Palette.Text, style = MaterialTheme.typography.titleMedium,
                    fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                place(row).takeIf { it.isNotEmpty() }?.let {
                    Text(it, color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
                }
            }
            if (row.canAnswer) {
                IconButton(onClick = onCall, modifier = Modifier.testTag("call")) {
                    Icon(Icons.Default.Call, "Call", tint = Palette.Green)
                }
            }
            if (row.machine == null) Remove(onRemove)
        }
        val terminal = row.machine?.url != null && agent.pane.isNotEmpty()
        val link = agent.link.startsWith("https://")
        if (terminal || link) {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.padding(start = 16.dp, bottom = 8.dp)) {
                if (terminal) OutlinedButton(onClick = onTerminal) { Text("Open terminal", color = Palette.Text) }
                if (link) OutlinedButton(onClick = onLink) {
                    Text(if (agent.link.startsWith("https://claude.ai/")) "Open in Claude" else "Open link", color = Palette.Text)
                }
            }
        }
        HorizontalDivider(color = Palette.Border)
        val list = rememberLazyListState()
        // A new line keeps the old one in place, so follow it, unless he reads further up.
        LaunchedEffect(lines.firstOrNull()?.id, agent.ask?.id) {
            if (list.firstVisibleItemIndex <= 2) list.scrollToItem(0)
        }
        LazyColumn(
            state = list,
            modifier = Modifier.weight(1f).fillMaxWidth().testTag("thread"),
            verticalArrangement = Arrangement.spacedBy(10.dp),
            contentPadding = PaddingValues(16.dp),
            reverseLayout = true,
        ) {
            agent.ask?.let { ask ->
                item(key = "ask") { AskCard(ask, enabled = row.canAnswer && !busy) { onAnswer(ask, it) } }
            }
            items(lines, key = { it.id }) { line ->
                when (line) {
                    is ThreadLine.Said -> Bubble(line.message, nowMillis)
                    is ThreadLine.Call -> CallMark(line.entry, nowMillis)
                }
            }
        }
        problem?.let {
            Text(it, color = Palette.Amber, style = MaterialTheme.typography.bodySmall,
                modifier = Modifier.padding(horizontal = 16.dp, vertical = 4.dp).testTag("problem"))
        }
        val whyNot = row.whyNot
        if (whyNot != null) {
            Text(whyNot, color = Palette.Dim, style = MaterialTheme.typography.bodyMedium,
                modifier = Modifier.padding(16.dp).testTag("why-not"))
        } else {
            ReplyBox(if (agent.ask != null) "Or say what to do instead" else "Reply to ${agent.name}", draft, replying, busy, onDraft, onSend)
        }
    }
}

@Composable
private fun Remove(onRemove: () -> Unit) {
    var menu by remember { mutableStateOf(false) }
    Box {
        IconButton(onClick = { menu = true }) { Icon(Icons.Default.MoreVert, "More", tint = Palette.Dim) }
        DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
            DropdownMenuItem(text = { Text("Remove from this phone") }, onClick = { menu = false; onRemove() })
        }
    }
}

@Composable
private fun ReplyBox(
    hint: String,
    draft: String,
    focused: Boolean,
    busy: Boolean,
    onDraft: (String) -> Unit,
    onSend: () -> Unit,
) {
    val focus = remember { FocusRequester() }
    LaunchedEffect(Unit) { if (focused) focus.requestFocus() }
    Row(verticalAlignment = Alignment.CenterVertically,
        modifier = Modifier.fillMaxWidth().padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 8.dp)) {
        OutlinedTextField(
            value = draft, onValueChange = onDraft,
            placeholder = {
                Text(hint, color = Palette.Dim, maxLines = 1, overflow = TextOverflow.Ellipsis)
            },
            shape = RoundedCornerShape(24.dp), maxLines = 4,
            modifier = Modifier.weight(1f).focusRequester(focus).testTag("reply"),
        )
        val ready = draft.isNotBlank() && !busy
        IconButton(enabled = ready, onClick = onSend, modifier = Modifier.testTag("send")) {
            Icon(Icons.AutoMirrored.Filled.Send, "Send", tint = if (ready) Palette.Green else Palette.Dim)
        }
    }
}

/** What an agent waits to be allowed, with the command or the file it is about. */
@Composable
private fun AskCard(ask: Ask, enabled: Boolean, onAnswer: (Boolean) -> Unit) {
    Column(
        Modifier.fillMaxWidth().border(2.dp, Palette.Amber, RoundedCornerShape(14.dp)).padding(14.dp).testTag("ask"),
    ) {
        Text(ask.title, color = Palette.Text, style = MaterialTheme.typography.titleSmall)
        if (ask.detail.isNotBlank()) {
            SelectionContainer {
                Text(ask.detail, color = Palette.Text, fontFamily = FontFamily.Monospace,
                    style = MaterialTheme.typography.bodySmall,
                    modifier = Modifier.fillMaxWidth().padding(top = 10.dp)
                        .background(Palette.Surface, RoundedCornerShape(8.dp)).padding(10.dp))
            }
        }
        if (enabled) {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.padding(top = 10.dp)) {
                AllowDeny(onAnswer)
            }
        }
    }
}

@Composable
private fun Bubble(m: AgentMessage, nowMillis: Long) {
    Box(Modifier.fillMaxWidth(), contentAlignment = if (m.mine) Alignment.CenterEnd else Alignment.CenterStart) {
        Column(
            Modifier.fillMaxWidth(0.87f)
                .background(if (m.mine) Palette.Green.copy(alpha = 0.18f) else Palette.Surface, RoundedCornerShape(14.dp))
                .padding(12.dp),
        ) {
            Row(Modifier.fillMaxWidth()) {
                Text(
                    when { m.mine -> "You"; m.level == "decision" -> "Needs you"; m.level == "blocker" -> "Blocked"; else -> "" },
                    color = when { m.mine -> Palette.Green; m.level == "blocker" -> Palette.Red; else -> Palette.Amber },
                    style = MaterialTheme.typography.labelSmall, modifier = Modifier.weight(1f),
                )
                Text(whenText(m.at * 1000, nowMillis), color = Palette.Dim, style = MaterialTheme.typography.labelSmall)
            }
            Spacer(Modifier.height(4.dp))
            SelectionContainer {
                Column {
                    if (m.title.removeSuffix("…") !in m.body) {
                        Text(m.title, color = Palette.Text, style = MaterialTheme.typography.bodyMedium)
                        if (m.body.isNotBlank()) Spacer(Modifier.height(4.dp))
                    }
                    if (m.body.isNotBlank()) Text(m.body, color = Palette.Text, style = MaterialTheme.typography.bodyMedium)
                }
            }
        }
    }
}

@Composable
private fun CallMark(e: HistoryEntry, nowMillis: Long) {
    val missed = e.title.startsWith("Missed") || e.title.startsWith("Declined")
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically) {
        Icon(Icons.Default.Call, contentDescription = null, tint = if (missed) Palette.Red else Palette.Dim,
            modifier = Modifier.height(12.dp))
        Spacer(Modifier.width(4.dp))
        Text("${e.title} · ${whenText(e.at * 1000, nowMillis)}",
            color = if (missed) Palette.Red else Palette.Dim, style = MaterialTheme.typography.labelSmall)
    }
}

internal sealed class ThreadLine(val id: String, val at: Long) {
    class Said(val message: AgentMessage) : ThreadLine(message.id, message.at)
    class Call(val entry: HistoryEntry) : ThreadLine(entry.id, entry.at)
}

/** The messages and the calls between them, newest first. */
internal fun threadLines(agent: Agent, calls: List<HistoryEntry>, sent: AgentMessage? = null): List<ThreadLine> {
    val said = agent.messages
        .filterNot { it.mine && it.title.startsWith("[call") } // what a call tells it; the call shows itself
        .filterNot { it.id == agent.ask?.id } // shown with its Allow and Deny
        .map { if (it.mine) it.copy(title = asSaid(it.title), body = asSaid(it.body)) else it }
    return (said.map { ThreadLine.Said(it) } + calls.map { ThreadLine.Call(it) })
        .sortedBy { it.at }.plus(listOfNotNull(sent).map { ThreadLine.Said(it) }).reversed()
}

/** His words without the mark that tells the agent how they came (docs/call.md). */
private fun asSaid(text: String) = text.removePrefix("[phone] ").removePrefix("[voice] ")

internal fun whenText(at: Long, now: Long): String {
    val mins = (now - at) / 60_000
    return when {
        mins < 1 -> "now"
        mins < 60 -> "$mins min"
        mins < 24 * 60 -> "${mins / 60} h"
        else -> DateFormat.getDateInstance(DateFormat.MEDIUM).format(Date(at))
    }
}
