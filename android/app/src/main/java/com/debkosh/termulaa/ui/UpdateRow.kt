package com.debkosh.termulaa.ui

import androidx.activity.compose.LocalActivity
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import io.github.sudiptadeb.amarit.Amarit
import io.github.sudiptadeb.amarit.Decision
import io.github.sudiptadeb.amarit.UpdateActivity

private sealed interface Check {
    data object Idle : Check
    data object Running : Check
    data object Current : Check
    data class NotOffered(val version: String) : Check
    data class Available(val d: Decision) : Check
    data class Failed(val why: String) : Check
}

/** The installed version, and a check that says what it found: up to date, a newer version, or why it failed. */
@Composable
fun UpdateRow(versionName: String) {
    val activity = LocalActivity.current
    val updater = Amarit.current
    var state by remember {
        mutableStateOf(updater?.lastDecision?.takeIf { it.update }?.let { Check.Available(it) } ?: Check.Idle)
    }

    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth()) {
        Column(Modifier.weight(1f)) {
            Text("termulaa $versionName", color = Palette.Text,
                fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodyMedium)
            val (line, color) = when (val s = state) {
                Check.Idle -> null to Palette.Dim
                Check.Running -> "Checking…" to Palette.Dim
                Check.Current -> "Up to date" to Palette.Dim
                is Check.Available -> "${s.d.version?.removePrefix("v")} is available" to Palette.Green
                is Check.NotOffered -> "${s.version} is out, not offered to this phone yet" to Palette.Dim
                is Check.Failed -> "Couldn't check: ${s.why}" to Palette.Red
            }
            if (line != null) Text(line, color = color, style = MaterialTheme.typography.bodySmall)
            (state as? Check.Available)?.d?.notes?.let {
                Text(it.trim(), color = Palette.Dim, style = MaterialTheme.typography.bodySmall,
                    modifier = Modifier.padding(top = 4.dp))
            }
        }
        when (val s = state) {
            Check.Running -> CircularProgressIndicator(
                color = Palette.Green, strokeWidth = 2.dp, modifier = Modifier.padding(end = 12.dp).size(20.dp),
            )
            is Check.Available -> Button(
                onClick = { activity?.let { UpdateActivity.show(it, s.d) } },
                colors = ButtonDefaults.buttonColors(containerColor = Palette.Green, contentColor = Palette.Bg),
            ) { Text("Update") }
            else -> if (updater != null) TextButton(onClick = {
                state = Check.Running
                updater.checkAsync { r ->
                    state = r.fold(
                        { d -> answer(d, updater.installed.versionName) },
                        { e -> Check.Failed(e.message ?: e.javaClass.simpleName) },
                    )
                }
            }) { Text(if (state == Check.Idle) "Check for updates" else "Check again", color = Palette.Green) }
        }
    }
}

// update false is also a skipped version or one outside the rollout: only the same version is up to date.
private fun answer(d: Decision, installed: String): Check {
    val latest = d.version?.removePrefix("v")
    return when {
        d.update -> Check.Available(d)
        latest == null || latest == installed.removePrefix("v") -> Check.Current
        else -> Check.NotOffered(latest)
    }
}
