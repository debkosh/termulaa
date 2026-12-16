package com.debkosh.termulaa.ui

import android.Manifest
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.core.net.toUri
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.navigation.NavHostController
import androidx.navigation.NavType
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.rememberNavController
import androidx.navigation.navArgument
import com.debkosh.termulaa.AppGraph
import com.debkosh.termulaa.core.Urls
import com.debkosh.termulaa.data.agentRows
import com.debkosh.termulaa.push.PushService
import com.debkosh.termulaa.push.PushWorker
import com.debkosh.termulaa.watch.WatchService
import com.debkosh.termulaa.work.CheckWorker
import kotlinx.coroutines.launch

object Routes {
    const val CONNECT = "connect"
    const val HOME = "home"
    const val AGENT = "agent/{key}?reply={reply}"
    const val TERMINAL = "terminal/{machineId}?tab={tab}&pane={pane}"

    /** [key] is an agent's row, or the sender of a notification. */
    fun agent(key: String, reply: Boolean = false) = "agent/${Uri.encode(key)}?reply=$reply"

    /** A machine's terminals; the one in [tab], or the one that shows terminal session [pane]. */
    fun terminal(machineId: String, tab: String = "", pane: String = "") =
        "terminal/$machineId?tab=${Uri.encode(tab)}&pane=${Uri.encode(pane)}"
}

@Composable
fun TermulaaNav(
    graph: AppGraph,
    startSignedIn: Boolean,
    versionName: String,
    pendingMachineId: String?,
    onDeepLinkConsumed: () -> Unit,
    /** The sender of a tapped notification. */
    pendingAgent: String? = null,
    onAgentConsumed: () -> Unit = {},
    pendingPairUri: String? = null,
    onPairLinkConsumed: () -> Unit = {},
) {
    val nav = rememberNavController()
    val context = LocalContext.current

    // Notification deep-link: navigate whenever MainActivity hands us an id.
    LaunchedEffect(pendingMachineId) {
        if (pendingMachineId != null) {
            nav.navigate(Routes.terminal(pendingMachineId)) {
                popUpTo(Routes.HOME) // an agent or an older terminal: drop them
            }
            onDeepLinkConsumed()
        }
    }
    LaunchedEffect(pendingAgent) {
        if (pendingAgent != null) {
            nav.navigate(Routes.agent(pendingAgent)) { popUpTo(Routes.HOME) }
            onAgentConsumed()
        }
    }

    // Pairing deep-link (termulaa://pair): make sure the Connect screen is up;
    // its composable consumes the URI and decides prefill vs auto-redeem.
    LaunchedEffect(pendingPairUri) {
        if (pendingPairUri != null && nav.currentDestination?.route != Routes.CONNECT) {
            nav.navigate(Routes.CONNECT) { launchSingleTop = true }
        }
    }

    NavHost(
        navController = nav,
        startDestination = if (startSignedIn) Routes.HOME else Routes.CONNECT,
    ) {
        composable(Routes.CONNECT) {
            val vm: ConnectViewModel = viewModel(initializer = { ConnectViewModel(graph) })
            val state by vm.state.collectAsState()
            val onSignedIn = {
                CheckWorker.schedule(context, 15)
                nav.navigate(Routes.HOME) {
                    popUpTo(Routes.CONNECT) { inclusive = true }
                }
            }
            LaunchedEffect(pendingPairUri) {
                if (pendingPairUri != null) {
                    vm.applyPairLink(pendingPairUri, onSuccess = onSignedIn)
                    onPairLinkConsumed()
                }
            }
            ConnectScreen(
                busy = state.busy,
                error = state.error,
                notice = state.notice,
                initialServerUrl = state.prefillServer
                    ?: graph.currentBase() ?: "https://termulaa.debkosh.com",
                initialCode = state.prefillCode ?: "",
                onPair = { url, code -> vm.pair(url, code, onSuccess = onSignedIn) },
                onPasswordSignIn = { url, user, pass ->
                    vm.connect(url, user, pass, onSuccess = onSignedIn)
                },
            )
        }

        composable(Routes.HOME) {
            val vm: HomeViewModel = viewModel(initializer = { HomeViewModel(graph) })
            val state by vm.state.collectAsState()
            val machines by graph.agents.machines.collectAsState()
            val entries by graph.pushHistory.entries.collectAsState()
            val rows = remember(machines, entries) { agentRows(machines, entries) }
            val snackbar = remember { SnackbarHostState() }
            val scope = rememberCoroutineScope()
            val goConnect = {
                nav.navigate(Routes.CONNECT) { popUpTo(Routes.HOME) { inclusive = true } }
            }

            NotificationPermissionRequest()
            PollWhileResumed(vm)

            HomeScreen(snackbar) { tab ->
                when (tab) {
                    HomeTab.AGENTS -> AgentsScreen(
                        rows = rows,
                        state = state,
                        onRefresh = vm::refresh,
                        onOpen = { nav.navigate(Routes.agent(it.key)) },
                        onReply = { nav.navigate(Routes.agent(it.key, reply = true)) },
                        onAnswer = { row, ask, allow ->
                            scope.launch { graph.agents.answer(row, ask, allow)?.let { snackbar.showSnackbar(it) } }
                        },
                        onGoConnect = goConnect,
                    )
                    HomeTab.TERMINALS -> TerminalsScreen(
                        state = state,
                        onRefresh = vm::refresh,
                        onOpen = { row, t -> nav.navigate(Routes.terminal(row.id, tab = t.id)) },
                        onNew = { row ->
                            scope.launch {
                                val id = row.machineUrl?.let { graph.client.newTerminal(it).valueOrNull() }
                                if (id != null) nav.navigate(Routes.terminal(row.id, tab = id))
                                else snackbar.showSnackbar("Could not open a terminal on ${row.label}.")
                            }
                        },
                        onMarkSeen = vm::markSeen,
                        onSetMuted = vm::setMuted,
                        onForget = vm::forget,
                        onAdd = { graph.currentBase()?.let { openUrl(context, Urls.join(it, "/terminals")) } },
                        onGoConnect = goConnect,
                    )
                    HomeTab.SETTINGS -> SettingsScreen { section ->
                        when (section) {
                            SettingsSection.NOTIFICATIONS -> PushSettings()
                            SettingsSection.CALLS -> CallSettings()
                            SettingsSection.MACHINES -> MachineSettingsPage(graph, onSignOut = { signOut(graph, nav, context) })
                            SettingsSection.PHONE -> AgentSettings()
                            SettingsSection.APP ->
                                AppSettings(versionName) { openUrl(context, "https://github.com/debkosh/termulaa") }
                        }
                    }
                }
            }
        }

        composable(
            Routes.AGENT,
            arguments = listOf(navArgument("reply") { type = NavType.BoolType; defaultValue = false }),
        ) { entry ->
            AgentScreen(
                key = entry.arguments?.getString("key").orEmpty(),
                replying = entry.arguments?.getBoolean("reply") == true,
                onBack = { nav.popBackStack(Routes.AGENT, inclusive = true) },
                onTerminal = { machineId, pane -> nav.navigate(Routes.terminal(machineId, pane = pane)) },
            )
        }

        composable(
            Routes.TERMINAL,
            arguments = listOf("tab", "pane").map { navArgument(it) { defaultValue = "" } },
        ) { entry ->
            val machineId = entry.arguments?.getString("machineId").orEmpty()
            val vm: TerminalViewModel =
                viewModel(initializer = { TerminalViewModel(graph) })
            val state by vm.state.collectAsState()
            // Named, so that a second tap on Back does not take the page below too.
            val back: () -> Unit = { nav.popBackStack(Routes.TERMINAL, inclusive = true) }
            // Loading / offline / failed states; TerminalScreen has its own.
            BackHandler(onBack = back)

            LaunchedEffect(machineId) {
                vm.load(machineId, entry.arguments?.getString("tab").orEmpty(), entry.arguments?.getString("pane").orEmpty())
            }
            // Leaving the terminal also bumps the seen watermark.
            DisposableEffect(machineId) {
                onDispose { vm.markSeen(machineId) }
            }

            when (val s = state) {
                TerminalState.Loading -> CenteredMessage { CircularProgressIndicator(color = Palette.Green) }
                is TerminalState.Ready -> TerminalScreen(
                    label = s.label,
                    terminalUrl = s.url,
                    onBack = back,
                    onAuthFailed = { vm.reloginForWebView() },
                )
                is TerminalState.Gone -> CenteredMessage {
                    Text("${s.label.ifBlank { "(unnamed)" }} is offline", color = Palette.Red)
                    Text(
                        "The machine must reconnect to the server first.",
                        color = Palette.Dim,
                        modifier = Modifier.padding(top = 6.dp),
                    )
                    Button(onClick = back, modifier = Modifier.padding(top = 18.dp)) {
                        Text("Back")
                    }
                }
                is TerminalState.Failed -> CenteredMessage {
                    Text(s.message, color = Palette.Red)
                    Button(onClick = back, modifier = Modifier.padding(top = 18.dp)) {
                        Text("Back")
                    }
                }
            }
        }
    }
}

@Composable
private fun CenteredMessage(content: @Composable () -> Unit) {
    Column(
        modifier = Modifier.fillMaxSize().padding(32.dp),
        verticalArrangement = Arrangement.Center,
        horizontalAlignment = Alignment.CenterHorizontally,
    ) { content() }
}

/** Ask for POST_NOTIFICATIONS once, on first reach of the home page (API 33+). */
@Composable
private fun NotificationPermissionRequest() {
    if (Build.VERSION.SDK_INT < 33) return
    val context = LocalContext.current
    val launcher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { /* denied is fine — the app just stays silent */ }
    LaunchedEffect(Unit) {
        val granted = ContextCompat.checkSelfPermission(
            context, Manifest.permission.POST_NOTIFICATIONS
        ) == android.content.pm.PackageManager.PERMISSION_GRANTED
        if (!granted) launcher.launch(Manifest.permission.POST_NOTIFICATIONS)
    }
}

/** Start/stop the 10s auto-poll with the RESUMED lifecycle state. */
@Composable
private fun PollWhileResumed(vm: HomeViewModel) {
    val owner = LocalLifecycleOwner.current
    DisposableEffect(owner, vm) {
        val observer = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_RESUME -> vm.startPolling()
                Lifecycle.Event.ON_PAUSE -> vm.stopPolling()
                else -> Unit
            }
        }
        owner.lifecycle.addObserver(observer)
        onDispose {
            owner.lifecycle.removeObserver(observer)
            vm.stopPolling()
        }
    }
}

@Composable
private fun MachineSettingsPage(graph: AppGraph, onSignOut: () -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val store = graph.store
    val poll by store.pollMinutes.collectAsState(initial = 15)
    val offline by store.offlineAlerts.collectAsState(initial = true)
    val watch by store.watchEnabled.collectAsState(initial = false)
    MachineSettings(
        serverUrl = graph.currentBase() ?: "",
        pollMinutes = poll,
        offlineAlerts = offline,
        watchOn = watch,
        onPollMinutes = { m ->
            scope.launch {
                store.setPollMinutes(m)
                CheckWorker.schedule(context, m)
            }
        },
        onOfflineAlerts = { on -> scope.launch { store.setOfflineAlerts(on) } },
        onWatch = { on ->
            scope.launch { store.setWatchEnabled(on) }
            if (on) WatchService.start(context) else WatchService.stop(context)
        },
        onSignOut = onSignOut,
        onNotificationSettings = {
            try {
                context.startActivity(
                    Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
                        .putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName)
                )
            } catch (_: Exception) {
            }
        },
    )
}

private fun signOut(graph: AppGraph, nav: NavHostController, context: android.content.Context) {
    graph.scope.launch {
        // Best-effort DELETE /api/app/tokens/self (keeps the dashboard's
        // "paired phones" list honest), then the unconditional local wipe.
        graph.client.signOut()
        if (graph.pushStore.onOwnServer) {
            graph.pushStore.leaveServer()
            PushService.stop(context)
            PushWorker.cancel(context)
        }
        graph.store.clearAll()
        graph.agents.clear()
        graph.setBase(null)
        CheckWorker.cancel(context)
        WatchService.stop(context)
        try {
            android.webkit.CookieManager.getInstance().removeAllCookies(null)
        } catch (_: Throwable) {
        }
    }
    nav.navigate(Routes.CONNECT) { popUpTo(0) { inclusive = true } }
}

internal fun openUrl(context: android.content.Context, url: String) {
    try {
        context.startActivity(Intent(Intent.ACTION_VIEW, url.toUri()))
    } catch (_: Exception) {
    }
}
