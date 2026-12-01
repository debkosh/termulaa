package com.debkosh.termulaa.call

import android.Manifest
import android.content.Intent
import android.os.Build
import android.os.Bundle
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Call
import androidx.compose.material.icons.filled.CallEnd
import androidx.compose.material.icons.filled.Mic
import androidx.compose.material.icons.filled.MicOff
import androidx.compose.material.icons.automirrored.filled.VolumeUp
import androidx.compose.material3.FilledIconButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import com.debkosh.termulaa.AppGraph
import com.debkosh.termulaa.push.Avatar
import com.debkosh.termulaa.ui.Palette
import com.debkosh.termulaa.ui.TermulaaTheme
import kotlinx.coroutines.delay

/** The call screen: who, how long, what was said, and the buttons. Shows over the lock screen. */
class CallActivity : ComponentActivity() {

    private val mic = registerForActivityResult(ActivityResultContracts.RequestPermission()) { ok ->
        if (ok) AppGraph.get(this).calls.answer() else AppGraph.get(this).calls.decline()
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (Build.VERSION.SDK_INT >= 27) {
            setShowWhenLocked(true)
            setTurnScreenOn(true)
        } else {
            @Suppress("DEPRECATION")
            window.addFlags(WindowManager.LayoutParams.FLAG_SHOW_WHEN_LOCKED or WindowManager.LayoutParams.FLAG_TURN_SCREEN_ON)
        }
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        handle(intent)
        val calls = AppGraph.get(this).calls
        setContent {
            TermulaaTheme {
                val state by calls.state.collectAsState()
                val s = state
                LaunchedEffect(s == null) { if (s == null) finish() }
                if (s != null) CallScreen(s, onAnswer = ::answer, onDecline = calls::decline,
                    onHangUp = calls::hangUp, onMute = calls::toggleMute, onSpeaker = calls::toggleSpeaker)
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handle(intent)
    }

    private fun handle(intent: Intent?) {
        if (intent?.action == ACTION_ANSWER) answer()
    }

    private fun answer() {
        val calls = AppGraph.get(this).calls
        if (calls.canListen()) calls.answer() else mic.launch(Manifest.permission.RECORD_AUDIO)
    }

    companion object {
        const val ACTION_ANSWER = "com.debkosh.termulaa.call.ANSWER"
    }
}

@Composable
fun CallScreen(
    s: CallState,
    onAnswer: () -> Unit,
    onDecline: () -> Unit,
    onHangUp: () -> Unit,
    onMute: () -> Unit,
    onSpeaker: () -> Unit,
) {
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(s.since) {
        while (true) {
            now = System.currentTimeMillis()
            delay(1000)
        }
    }
    Column(
        Modifier.fillMaxSize().background(Palette.Bg).statusBarsPadding().navigationBarsPadding().padding(24.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Spacer(Modifier.height(24.dp))
        val avatar = remember(s.sender) { Avatar.bitmap(s.sender, 288).asImageBitmap() }
        Image(avatar, contentDescription = null, modifier = Modifier.size(96.dp))
        Spacer(Modifier.height(16.dp))
        Text(Avatar.name(s.sender), color = Palette.Text, style = MaterialTheme.typography.headlineSmall,
            textAlign = TextAlign.Center)
        Avatar.project(s.sender).takeIf { it.isNotEmpty() }?.let {
            Text(it, color = Palette.Dim, style = MaterialTheme.typography.bodyMedium)
        }
        Spacer(Modifier.height(8.dp))
        val status = when {
            s.ringing && s.outgoing -> "Calling…"
            s.ringing -> "Session call"
            s.hearing -> "Listening to you…"
            else -> listOf(duration(now - s.since), s.doing).filter { it.isNotEmpty() }.joinToString(" · ")
        }
        Text(status, color = if (s.hearing) Palette.Green else Palette.Dim, style = MaterialTheme.typography.bodyMedium,
            modifier = Modifier.testTag("call-status"))

        val list = rememberLazyListState()
        LaunchedEffect(s.lines.size) { if (s.lines.isNotEmpty()) list.animateScrollToItem(s.lines.size - 1) }
        LazyColumn(
            state = list,
            modifier = Modifier.weight(1f).fillMaxWidth().padding(vertical = 16.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            items(s.lines) { line -> Said(line) }
        }

        if (s.ringing && !s.outgoing) {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceEvenly) {
                Round(Icons.Default.CallEnd, "Decline", Palette.Red, onDecline)
                Round(Icons.Default.Call, "Answer", Palette.Green, onAnswer)
            }
        } else {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceEvenly,
                verticalAlignment = Alignment.CenterVertically) {
                Round(if (s.muted) Icons.Default.MicOff else Icons.Default.Mic, if (s.muted) "Unmute" else "Mute",
                    if (s.muted) Palette.Amber else Palette.Surface, onMute, enabled = !s.ringing)
                Round(Icons.Default.CallEnd, "Hang up", Palette.Red, onHangUp)
                Round(Icons.AutoMirrored.Filled.VolumeUp, "Speaker",
                    if (s.onSpeaker) Palette.Green else Palette.Surface, onSpeaker, enabled = !s.ringing)
            }
        }
        Spacer(Modifier.height(16.dp))
    }
}

@Composable
private fun Said(line: CallLine) {
    Box(Modifier.fillMaxWidth(), contentAlignment = if (line.mine) Alignment.CenterEnd else Alignment.CenterStart) {
        Text(
            line.text,
            color = if (line.mine) Palette.Bg else Palette.Text,
            style = MaterialTheme.typography.bodyMedium,
            modifier = Modifier.fillMaxWidth(0.85f)
                .background(if (line.mine) Palette.Green else Palette.Surface, RoundedCornerShape(14.dp))
                .padding(horizontal = 12.dp, vertical = 8.dp),
        )
    }
}

@Composable
private fun Round(icon: ImageVector, label: String, color: Color, onClick: () -> Unit, enabled: Boolean = true) {
    Column(horizontalAlignment = Alignment.CenterHorizontally) {
        FilledIconButton(
            onClick = onClick, enabled = enabled,
            colors = IconButtonDefaults.filledIconButtonColors(containerColor = color, contentColor = Color.White),
            modifier = Modifier.size(64.dp).testTag("call-$label"),
            shape = CircleShape,
        ) { Icon(icon, contentDescription = label, modifier = Modifier.size(28.dp)) }
        Spacer(Modifier.height(6.dp))
        Text(label, color = Palette.Dim, style = MaterialTheme.typography.labelSmall)
    }
}

private fun duration(ms: Long): String {
    val s = (ms / 1000).coerceAtLeast(0)
    return "%d:%02d".format(s / 60, s % 60)
}
