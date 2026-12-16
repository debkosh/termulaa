package com.debkosh.termulaa

import android.content.Context
import android.webkit.CookieManager
import com.debkosh.termulaa.data.AgentsRepository
import com.debkosh.termulaa.data.MachinesRepository
import com.debkosh.termulaa.net.EncryptedSecretStore
import com.debkosh.termulaa.net.MemdClient
import com.debkosh.termulaa.net.MemdCookieJar
import com.debkosh.termulaa.net.MemdError
import com.debkosh.termulaa.net.Outcome
import com.debkosh.termulaa.notify.AndroidNotifier
import com.debkosh.termulaa.push.History
import com.debkosh.termulaa.push.Inbox
import com.debkosh.termulaa.push.Popup
import com.debkosh.termulaa.push.PushNotifier
import com.debkosh.termulaa.push.PushService
import com.debkosh.termulaa.push.PushStore
import com.debkosh.termulaa.push.Speaker
import com.debkosh.termulaa.store.AppStore
import com.debkosh.termulaa.work.CheckRunner
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking

/**
 * Manual DI. One instance per process, reachable from activities, workers and
 * services via [AppGraph.get].
 */
class AppGraph private constructor(private val context: Context) {

    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)

    val store = AppStore(context)

    private val secrets = EncryptedSecretStore(context)

    /**
     * The server base URL lives in DataStore (async) but OkHttp needs it
     * synchronously; this volatile mirror is kept in sync by the collector
     * below, with a one-time blocking read as the cold-start fallback (only
     * ever hit on a background/IO thread inside the client).
     */
    @Volatile private var baseCache: String? = null
    @Volatile private var baseLoaded = false

    init {
        scope.launch {
            store.serverUrl.collect {
                baseCache = it
                baseLoaded = true
            }
        }
    }

    fun currentBase(): String? {
        if (!baseLoaded) {
            baseCache = runBlocking { store.serverUrlNow() }
            baseLoaded = true
        }
        return baseCache
    }

    /** Sets the in-memory base immediately (Connect flow, pre-persist). */
    fun setBase(url: String?) {
        baseCache = url
        baseLoaded = true
    }

    /**
     * Cookie bridge, OkHttp jar → android.webkit.CookieManager: whenever the
     * memd_session cookie changes, mirror it for the base origin so the
     * WebView terminal shares the session. Guarded — the WebView provider can
     * be missing/broken on exotic devices and must never take the app down.
     */
    val cookieJar = MemdCookieJar(secrets) { url, header ->
        try {
            val cm = CookieManager.getInstance()
            if (header != null) {
                cm.setCookie(url.toString(), "$header; Path=/", null)
                cm.flush()
            }
        } catch (_: Throwable) {
            // No WebView / dead provider: API polling still works fine.
        }
    }

    val client = MemdClient(
        baseProvider = ::currentBase,
        creds = secrets,
        cookieJar = cookieJar,
    )

    /** Re-push the stored cookie into the WebView jar (Terminal screen open). */
    fun syncCookieToWebView() {
        val base = currentBase() ?: return
        val header = cookieJar.currentCookieHeader() ?: return
        try {
            val cm = CookieManager.getInstance()
            cm.setCookie(base, "$header; Path=/", null)
            cm.flush()
        } catch (_: Throwable) {
        }
    }

    val notifier: AndroidNotifier by lazy { AndroidNotifier(context) }

    val agents by lazy { AgentsRepository(client, java.io.File(context.noBackupFilesDir, "agents.json")) }

    val repository by lazy { MachinesRepository(client, store, agents) }

    val checkRunner by lazy { CheckRunner(client, store, notifier) }

    // Phone notifications from `termulaa notify` (docs/notify.md).
    val pushStore by lazy { PushStore(context) }

    /**
     * Has the paired server make this phone's notification channel, and listens
     * on it. Null when it does, else why not.
     */
    suspend fun listenOnOwnServer(): String? = when (val out = client.phoneChannel(pushStore.makeKeys())) {
        is Outcome.Ok -> {
            pushStore.useOwnServer(out.value)
            if (pushStore.enabled) PushService.reconnect(context)
            null
        }
        is Outcome.Err -> when (val e = out.error) {
            is MemdError.Http -> if (e.code == 404) "This server has no notifications." else "The server answered ${e.code}."
            is MemdError.Network -> "Can't reach the server."
            else -> "Pair this phone with the server first."
        }
    }

    val pushNotifier by lazy { PushNotifier(context) { pushStore.voiceMode } }
    val speaker by lazy { Speaker(context, pushStore) }
    val pushHistory by lazy { History(java.io.File(context.noBackupFilesDir, "notifications.json")) }
    val popup by lazy { Popup(context, pushStore) }
    val replier by lazy { com.debkosh.termulaa.call.Replier(client) }
    val ears by lazy {
        com.debkosh.termulaa.speech.Ears(context, pushStore, com.debkosh.termulaa.speech.PhoneWhisper(context, scope), replier)
    }
    val recognitionTest by lazy { com.debkosh.termulaa.speech.RecognitionTest(context, ears) }
    val calls by lazy {
        com.debkosh.termulaa.call.Calls(context, pushStore, pushHistory, replier, speaker, ears) { m ->
            val sender = m.from?.takeIf { it.isNotBlank() } ?: "termulaa"
            pushNotifier.show(m, false, pushHistory.recent(sender, PushNotifier.RECENT))
        }
    }
    val pushInbox by lazy {
        Inbox(
            store = pushStore,
            show = { m, silent ->
                val sender = m.from?.takeIf { it.isNotBlank() } ?: "termulaa"
                pushNotifier.show(m, silent, pushHistory.recent(sender, PushNotifier.RECENT))
            },
            cancel = { key ->
                pushNotifier.cancel(key)
                speaker.drop(key)
                pushHistory.markTaken(key)
            },
            popup = popup::offer,
            call = calls::offer,
            speak = { m ->
                val key = m.key ?: m.from ?: "termulaa"
                // Heard in full: the notification has done its job.
                speaker.queue(Speaker.line(m.from ?: "termulaa", m.title ?: "", m.body, pushStore.speakBody), key) { pushNotifier.cancel(key) }
            },
            canSpeak = { m ->
                val channel = pushNotifier.channelFor(m.level ?: "")
                channel != null && pushNotifier.channelOn(channel) && speaker.quietReason() == null && !calls.inCall
            },
            record = { pushHistory.add(it) },
        )
    }

    companion object {
        // The graph holds only the APPLICATION context (see get()), which has
        // process lifetime — this is not the leak the lint check fears.
        @android.annotation.SuppressLint("StaticFieldLeak")
        @Volatile private var instance: AppGraph? = null

        fun get(context: Context): AppGraph =
            instance ?: synchronized(this) {
                instance ?: AppGraph(context.applicationContext).also { instance = it }
            }
    }
}
