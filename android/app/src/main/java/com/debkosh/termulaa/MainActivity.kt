package com.debkosh.termulaa

import android.content.Context
import android.content.Intent
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import com.debkosh.termulaa.ui.TermulaaNav
import io.github.sudiptadeb.amarit.Amarit
import com.debkosh.termulaa.ui.TermulaaTheme
import kotlinx.coroutines.runBlocking

class MainActivity : ComponentActivity() {

    /** Machine id from a tapped notification, consumed by the nav host. */
    private var pendingMachineId by mutableStateOf<String?>(null)

    /** A tapped notification, whose agent is to be opened. */
    private var pendingAgent by mutableStateOf<OpenAgent?>(null)

    /** termulaa://pair deep-link URI, consumed by the Connect screen. */
    private var pendingPairUri by mutableStateOf<String?>(null)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val graph = AppGraph.get(this)
        try {
            Amarit.start(this, Amarit.dark(true), Amarit.accent(0xFF34D399.toInt())) // android/amarit.json
        } catch (e: Exception) { // an updater must never take the app down
            android.util.Log.w("termulaa", "update check not started", e)
        }

        // Android opens the app again, from recents or after an update, with the
        // intent that first opened it. That one was followed then.
        val replayed = savedInstanceState != null || intent.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY != 0
        if (!replayed) {
            pendingMachineId = extractMachineId(intent)
            pendingAgent = extractAgent(intent)
            // The launcher replays it too, without saying so; a used code is known by its link.
            pendingPairUri = extractPairUri(intent)?.takeIf { it != runBlocking { graph.store.usedPairLinkNow() } }
        }

        // One tiny synchronous read to pick the start destination; the prefs
        // file is a few hundred bytes.
        val startSignedIn = runBlocking { graph.store.serverUrlNow() } != null &&
            (graph.client.hasAppToken() || graph.client.hasCredentials())

        val versionName = try {
            packageManager.getPackageInfo(packageName, 0).versionName ?: "?"
        } catch (_: Exception) {
            "?"
        }

        setContent {
            TermulaaTheme {
                TermulaaNav(
                    graph = graph,
                    startSignedIn = startSignedIn,
                    versionName = versionName,
                    pendingMachineId = pendingMachineId,
                    onDeepLinkConsumed = { pendingMachineId = null },
                    pendingAgent = pendingAgent,
                    onAgentConsumed = { pendingAgent = null },
                    pendingPairUri = pendingPairUri,
                    onPairLinkConsumed = { pendingPairUri = null },
                )
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        // singleTask: a notification tap or pairing link while running lands here.
        extractMachineId(intent)?.let { pendingMachineId = it }
        extractAgent(intent)?.let { pendingAgent = it }
        extractPairUri(intent)?.let { pendingPairUri = it }
    }

    private fun extractAgent(intent: Intent?): OpenAgent? {
        if (intent?.action != ACTION_OPEN_AGENT) return null
        return OpenAgent(intent.getStringExtra(EXTRA_SENDER) ?: return null, intent.getStringExtra(EXTRA_LINK).orEmpty())
    }

    private fun extractMachineId(intent: Intent?): String? {
        if (intent?.action != ACTION_OPEN_MACHINE) return null
        return intent.getStringExtra(EXTRA_MACHINE_ID)?.takeIf { it.isNotBlank() }
    }

    /**
     * The raw termulaa://pair?... URI from a VIEW intent, or null. Parsing and
     * the auto-redeem-vs-prefill decision live in core.PairLink (pure, tested);
     * here we only recognize the scheme.
     */
    private fun extractPairUri(intent: Intent?): String? {
        if (intent?.action != Intent.ACTION_VIEW) return null
        val data = intent.data ?: return null
        return data.toString().takeIf { data.scheme == "termulaa" }
    }

    companion object {
        const val ACTION_OPEN_MACHINE = "com.debkosh.termulaa.OPEN_MACHINE"
        const val EXTRA_MACHINE_ID = "machine_id"
        private const val ACTION_OPEN_AGENT = "com.debkosh.termulaa.OPEN_AGENT"
        private const val EXTRA_SENDER = "sender"
        private const val EXTRA_LINK = "link"

        /** Opens the agent whose notifications come from [sender], and the browser when [link] is its page. */
        fun openAgent(context: Context, sender: String, link: String? = null): Intent =
            Intent(context, MainActivity::class.java).setAction(ACTION_OPEN_AGENT)
                .putExtra(EXTRA_SENDER, sender).putExtra(EXTRA_LINK, link)
    }
}

/** What a tapped notification opens. */
data class OpenAgent(val sender: String, val link: String)
