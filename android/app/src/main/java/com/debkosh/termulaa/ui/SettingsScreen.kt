package com.debkosh.termulaa.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Call
import androidx.compose.material.icons.filled.Computer
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.Notifications
import androidx.compose.material.icons.filled.PhoneAndroid
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp

enum class SettingsSection(val title: String, val about: String, val icon: ImageVector) {
    NOTIFICATIONS("Notifications", "What tells you, how it sounds, and cards on screen", Icons.Default.Notifications),
    CALLS("Calls", "Whether agents may ring, and who hears you", Icons.Default.Call),
    MACHINES("Machines", "The server, Claude Code, and alerts", Icons.Default.Computer),
    PHONE("This phone", "Let your agents run commands here", Icons.Default.PhoneAndroid),
    APP("App", "Version and updates", Icons.Default.Info),
}

/** The Settings tab: a list of sections, each with a page of its own. */
@Composable
fun SettingsScreen(section: @Composable (SettingsSection) -> Unit) {
    var open by rememberSaveable { mutableStateOf<SettingsSection?>(null) }
    val shown = open
    if (shown == null) {
        Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState())) {
            SettingsSection.entries.forEach { s ->
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    modifier = Modifier.fillMaxWidth().clickable { open = s }.testTag("settings-${s.name}")
                        .padding(horizontal = 20.dp, vertical = 16.dp),
                ) {
                    Icon(s.icon, contentDescription = null, tint = Palette.Dim)
                    Spacer(Modifier.width(18.dp))
                    Column {
                        Text(s.title, color = Palette.Text, style = MaterialTheme.typography.titleMedium)
                        Text(s.about, color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
                    }
                }
                HorizontalDivider(color = Palette.Border)
            }
        }
        return
    }
    BackHandler { open = null }
    Column(Modifier.fillMaxSize()) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            IconButton(onClick = { open = null }) {
                Icon(Icons.AutoMirrored.Filled.ArrowBack, "Back to Settings", tint = Palette.Dim)
            }
            Text(shown.title, color = Palette.Text, style = MaterialTheme.typography.titleMedium)
        }
        Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 20.dp)) {
            section(shown)
            Spacer(Modifier.height(24.dp))
        }
    }
}

@Composable
fun AppSettings(versionName: String, onOpenProject: () -> Unit) {
    SectionLabel("About")
    UpdateRow(versionName)
    TextButton(onClick = onOpenProject) {
        Text("github.com/debkosh/termulaa", color = Palette.Green,
            fontFamily = FontFamily.Monospace)
    }
}

@Composable
internal fun SectionLabel(text: String) {
    Spacer(Modifier.height(16.dp))
    Text(text.uppercase(), color = Palette.Dim, style = MaterialTheme.typography.labelSmall)
    Spacer(Modifier.height(8.dp))
}

@Composable
internal fun SettingsDivider() {
    Spacer(Modifier.height(14.dp))
    HorizontalDivider(color = Palette.Border)
}
