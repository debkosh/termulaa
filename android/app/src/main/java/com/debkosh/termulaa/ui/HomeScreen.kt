package com.debkosh.termulaa.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material.icons.filled.SmartToy
import androidx.compose.material.icons.filled.Terminal
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.NavigationBarItemDefaults
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.unit.dp
import com.debkosh.termulaa.R
import com.debkosh.termulaa.core.Times
import com.debkosh.termulaa.data.MachineRow

/** Why the lists below may be old, or empty. */
sealed class HomeBanner {
    object SignedOut : HomeBanner()
    object RcDisabled : HomeBanner()
    data class ViewHost(val host: String) : HomeBanner()
    data class NetworkError(val lastUpdatedMillis: Long?) : HomeBanner()
}

data class HomeUiState(
    val loading: Boolean = false,
    val refreshing: Boolean = false,
    val rows: List<MachineRow> = emptyList(),
    val banner: HomeBanner? = null,
    val nowMillis: Long = System.currentTimeMillis(),
)

enum class HomeTab(val label: String) { AGENTS("Agents"), TERMINALS("Terminals"), SETTINGS("Settings") }

/** The app's three places, the same as the website's (docs/agents.md). */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun HomeScreen(
    snackbar: SnackbarHostState = remember { SnackbarHostState() },
    content: @Composable (HomeTab) -> Unit,
) {
    var tab by rememberSaveable { mutableStateOf(HomeTab.AGENTS) }
    Scaffold(
        containerColor = Palette.Bg,
        snackbarHost = { SnackbarHost(snackbar) },
        topBar = {
            TopAppBar(
                colors = TopAppBarDefaults.topAppBarColors(containerColor = Palette.Bg, titleContentColor = Palette.Text),
                title = {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Box(Modifier.size(32.dp).background(Color.Black, RoundedCornerShape(8.dp))) {
                            Icon(painterResource(R.drawable.ic_launcher_foreground), contentDescription = null,
                                tint = Color.Unspecified, modifier = Modifier.fillMaxSize())
                        }
                        Spacer(Modifier.width(12.dp))
                        Text("termulaa")
                    }
                },
            )
        },
        bottomBar = {
            NavigationBar(containerColor = Palette.Surface) {
                HomeTab.entries.forEach { t ->
                    NavigationBarItem(
                        selected = tab == t, onClick = { tab = t },
                        icon = {
                            Icon(when (t) {
                                HomeTab.AGENTS -> Icons.Default.SmartToy
                                HomeTab.TERMINALS -> Icons.Default.Terminal
                                HomeTab.SETTINGS -> Icons.Default.Settings
                            }, contentDescription = null)
                        },
                        label = { Text(t.label) },
                        colors = NavigationBarItemDefaults.colors(
                            selectedIconColor = Palette.Bg, indicatorColor = Palette.Green,
                            selectedTextColor = Palette.Text, unselectedIconColor = Palette.Dim,
                            unselectedTextColor = Palette.Dim,
                        ),
                        modifier = Modifier.testTag("tab-${t.label}"),
                    )
                }
            }
        },
    ) { padding -> Box(Modifier.padding(padding).fillMaxSize()) { content(tab) } }
}

@Composable
fun BannerCard(banner: HomeBanner, onGoConnect: () -> Unit) {
    Card(
        modifier = Modifier.fillMaxWidth().testTag("banner"),
        colors = CardDefaults.cardColors(containerColor = Palette.Surface),
        shape = RoundedCornerShape(10.dp),
    ) {
        Column(Modifier.padding(14.dp)) {
            when (banner) {
                HomeBanner.SignedOut -> {
                    Text("Signed out", color = Palette.Red)
                    Text(
                        "Your session ended and sign-in failed.",
                        color = Palette.Dim,
                        style = MaterialTheme.typography.bodySmall,
                    )
                    TextButton(onClick = onGoConnect) { Text("Connect", color = Palette.Green) }
                }
                HomeBanner.RcDisabled -> {
                    Text("Remote terminals are disabled on this server", color = Palette.Amber)
                    Text(
                        "Turn remote terminals on at the server to use this app.",
                        color = Palette.Dim,
                        style = MaterialTheme.typography.bodySmall,
                    )
                }
                is HomeBanner.ViewHost -> {
                    Text("Dedicated view host", color = Palette.Amber)
                    Text(
                        "This server uses a dedicated view host (${banner.host}); " +
                            "not yet supported by the app. Use the browser instead.",
                        color = Palette.Dim,
                        style = MaterialTheme.typography.bodySmall,
                    )
                }
                is HomeBanner.NetworkError -> {
                    Text("Can't reach the server", color = Palette.Red)
                    val updated = banner.lastUpdatedMillis?.let {
                        "last updated ${Times.relative(it, System.currentTimeMillis())}"
                    } ?: "showing what was read last"
                    Text(updated, color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
                }
            }
        }
    }
}
