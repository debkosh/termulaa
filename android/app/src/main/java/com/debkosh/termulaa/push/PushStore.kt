package com.debkosh.termulaa.push

import android.content.Context
import com.debkosh.termulaa.net.EncryptedSecretStore
import com.debkosh.termulaa.net.SecretStore
import com.debkosh.termulaa.speech.Recognition
import com.debkosh.termulaa.speech.Vocabulary

/**
 * Phone-notification state, in its own encrypted file so signing out
 * does not touch it: the private key, the topic, the stream cursor and the
 * speech choices.
 */
class PushStore(private val s: SecretStore) {

    constructor(context: Context) : this(EncryptedSecretStore(context, FILE))

    val identity: String? get() = s.get(K_IDENTITY)
    val recipient: String? get() = s.get(K_RECIPIENT)
    /** The same key as [recipient], base64, for the phone's own test message. */
    val publicKey: String? get() = s.get(K_PUBLIC)
    /** https://ntfy.sh/<topic> */
    val endpoint: String? get() = s.get(K_ENDPOINT)

    val isSetUp: Boolean get() = identity != null && recipient != null && endpoint != null

    /** What `termulaa notify setup` takes: "<endpoint> <age1…>". */
    val setupLine: String? get() = if (isSetUp) "$endpoint $recipient" else null

    var enabled: Boolean
        get() = s.get(K_ENABLED) == "1"
        set(v) = s.put(K_ENABLED, if (v) "1" else null)

    var speakDecision: Boolean
        get() = s.get(K_SPEAK_DECISION) != "0"
        set(v) = s.put(K_SPEAK_DECISION, if (v) null else "0")

    var speakBlocker: Boolean
        get() = s.get(K_SPEAK_BLOCKER) != "0"
        set(v) = s.put(K_SPEAK_BLOCKER, if (v) null else "0")

    /** Finished updates are only shown unless this is on. */
    var speakInfo: Boolean
        get() = s.get(K_SPEAK_INFO) == "1"
        set(v) = s.put(K_SPEAK_INFO, if (v) "1" else null)

    /** The text-to-speech voice's name; null is the engine's default. */
    var voice: String?
        get() = s.get(K_VOICE)
        set(v) = s.put(K_VOICE, v)

    var speechRate: Float
        get() = s.get(K_RATE)?.toFloatOrNull() ?: 1f
        set(v) = s.put(K_RATE, v.toString())

    /** 0..1, on top of the media volume. */
    var speechVolume: Float
        get() = s.get(K_VOLUME)?.toFloatOrNull() ?: 1f
        set(v) = s.put(K_VOLUME, v.toString())

    /** What shows on screen over other apps when it arrives. */
    enum class PopupMode { OFF, IMPORTANT, ALL }

    var popupMode: PopupMode
        get() = s.get(K_POPUP)?.let { runCatching { PopupMode.valueOf(it) }.getOrNull() } ?: PopupMode.OFF
        set(v) = s.put(K_POPUP, v.name)

    /** Seconds a popup stays; decisions and blockers stay twice as long. */
    var popupSeconds: Int
        get() = s.get(K_POPUP_SECONDS)?.toIntOrNull() ?: 6
        set(v) = s.put(K_POPUP_SECONDS, v.toString())

    /** Speak through the phone's own speaker when no earphones are in. */
    var speakOnSpeaker: Boolean
        get() = s.get(K_SPEAKER) == "1"
        set(v) = s.put(K_SPEAKER, if (v) "1" else null)

    /** Read the details (the body) aloud after the title, not only show them. */
    var speakBody: Boolean
        get() = s.get(K_SPEAK_BODY) == "1"
        set(v) = s.put(K_SPEAK_BODY, if (v) "1" else null)

    /** Shake the phone or turn it face down to stop the voice (on by default). */
    var gestureStop: Boolean
        get() = s.get(K_GESTURE) != "0"
        set(v) = s.put(K_GESTURE, if (v) null else "0")

    /**
     * Whether he takes calls (docs/call.md): sessions only ever notify, and
     * this decides whether a notification rings, connects by itself, or stays
     * a notification.
     */
    enum class Availability { OFF, RING, CONNECT }

    var availability: Availability
        get() = s.get(K_AVAILABILITY)?.let { runCatching { Availability.valueOf(it) }.getOrNull() } ?: Availability.OFF
        set(v) = s.put(K_AVAILABILITY, if (v == Availability.OFF) null else v.name)

    /** Which levels become calls when he is available: decisions and blockers by default. */
    var callInfo: Boolean
        get() = s.get(K_CALL_INFO) == "1"
        set(v) = s.put(K_CALL_INFO, if (v) "1" else null)

    var callDecision: Boolean
        get() = s.get(K_CALL_DECISION) != "0"
        set(v) = s.put(K_CALL_DECISION, if (v) null else "0")

    var callBlocker: Boolean
        get() = s.get(K_CALL_BLOCKER) != "0"
        set(v) = s.put(K_CALL_BLOCKER, if (v) null else "0")

    /** Ring with no earphones in too (else only with them). */
    var callAlways: Boolean
        get() = s.get(K_CALL_ALWAYS) == "1"
        set(v) = s.put(K_CALL_ALWAYS, if (v) "1" else null)

    /** In a call, the app reads back what it sent, in its own voice (and says when it could not). */
    var callNarrate: Boolean
        get() = s.get(K_CALL_NARRATE) != "0"
        set(v) = s.put(K_CALL_NARRATE, if (v) null else "0")

    /**
     * Who turns his voice into text in a call. Before 0.10 it was a switch,
     * online or offline; its "offline" carries over as on device.
     */
    var recognition: Recognition
        get() = s.get(K_RECOGNITION)?.let { runCatching { Recognition.valueOf(it) }.getOrNull() }
            ?: if (s.get(K_CALL_ONLINE) == "0") Recognition.ANDROID_DEVICE else Recognition.ANDROID_ONLINE
        set(v) = s.put(K_RECOGNITION, v.name)

    /** The Google Cloud Speech-to-Text API key he pasted; kept only here, never shown or logged. */
    var googleSpeechKey: String?
        get() = s.get(K_GOOGLE_KEY)
        set(v) = s.put(K_GOOGLE_KEY, v?.trim()?.takeIf { it.isNotEmpty() })

    /** The words recognizers should expect, one per line (Google's phrase hints). */
    var vocabulary: List<String>
        get() = s.get(K_VOCABULARY)?.let { Vocabulary.parse(it) } ?: Vocabulary.DEFAULT
        set(v) = s.put(K_VOCABULARY, v.joinToString("\n"))

    /** Silence that ends what he said in a call, in milliseconds. */
    var callPauseMillis: Int
        get() = s.get(K_CALL_PAUSE)?.toIntOrNull() ?: 2500
        set(v) = s.put(K_CALL_PAUSE, v.toString())

    fun callsLevel(level: String?): Boolean = when (level) {
        "decision" -> callDecision
        "blocker" -> callBlocker
        "info" -> callInfo
        else -> false
    }

    /** Pause music for the line instead of lowering it. */
    var pauseMusic: Boolean
        get() = s.get(K_PAUSE) == "1"
        set(v) = s.put(K_PAUSE, if (v) "1" else null)

    /** Which levels are spoken, as the listening notification's buttons set them. */
    var voiceMode: VoiceMode
        get() = when {
            speakInfo && speakDecision && speakBlocker -> VoiceMode.ALL
            !speakInfo && speakDecision && speakBlocker -> VoiceMode.IMPORTANT
            !speakInfo && !speakDecision && !speakBlocker -> VoiceMode.NONE
            else -> VoiceMode.CUSTOM
        }
        set(v) {
            speakInfo = v == VoiceMode.ALL
            speakDecision = v == VoiceMode.ALL || v == VoiceMode.IMPORTANT
            speakBlocker = speakDecision
        }

    enum class VoiceMode { ALL, IMPORTANT, NONE, CUSTOM }

    /** The id of the last ntfy message handled: the `since=` of the next connect. */
    var lastId: String?
        get() = s.get(K_LAST_ID)
        set(v) = s.put(K_LAST_ID, v)

    /**
     * Whether [endpoint] is the channel the paired server made for this phone.
     * The machines paired there then find it by themselves, and it ends when
     * the phone is un-paired.
     */
    val onOwnServer: Boolean get() = s.get(K_OWN_SERVER) == "1"

    /** Makes the key pair once; the public half, "age1…", for senders. */
    @Synchronized
    fun makeKeys(): String {
        recipient?.let { return it }
        val keys = PushCrypto.newKeyPair()
        s.put(K_IDENTITY, keys.identity)
        s.put(K_PUBLIC, keys.publicKey)
        s.put(K_RECIPIENT, keys.recipient)
        return keys.recipient
    }

    /** Makes the key pair and topic once. */
    @Synchronized
    fun setUp(server: String = DEFAULT_SERVER) {
        if (isSetUp) return
        makeKeys()
        s.put(K_ENDPOINT, server.trimEnd('/') + "/" + PushCrypto.newTopic())
    }

    /** Listens on the channel the paired server made for this phone. */
    @Synchronized
    fun useOwnServer(url: String) {
        if (url != endpoint) s.put(K_LAST_ID, null)
        s.put(K_ENDPOINT, url)
        s.put(K_OWN_SERVER, "1")
    }

    /** The server's channel ended with the pairing. The keys and choices stay. */
    @Synchronized
    fun leaveServer() {
        s.put(K_ENDPOINT, null)
        s.put(K_OWN_SERVER, null)
        s.put(K_LAST_ID, null)
        enabled = false
    }

    /**
     * Listens on [address] from now on: a server's notification channel, or any
     * ntfy topic. The keys stay, so each computer only needs the new setup
     * line. Null when it is not an https address with a long path.
     */
    @Synchronized
    fun useAddress(address: String): String? {
        val url = address.trim().trimEnd('/')
        val path = url.removePrefix("https://").substringAfter('/', "")
        if (!url.startsWith("https://") || path.length < 16 || url.any { it.isWhitespace() }) return null
        s.put(K_ENDPOINT, url)
        s.put(K_OWN_SERVER, null)
        // An id from the old server means nothing to the new one.
        s.put(K_LAST_ID, null)
        return url
    }

    /**
     * True the first time an id is seen. The stream and the poll worker can
     * both deliver one message; the last [RECENT] ids decide.
     */
    @Synchronized
    fun firstSight(id: String): Boolean {
        val recent = s.get(K_RECENT)?.split(',')?.filter { it.isNotEmpty() } ?: emptyList()
        if (id in recent) return false
        s.put(K_RECENT, (recent + id).takeLast(RECENT).joinToString(","))
        return true
    }

    companion object {
        const val DEFAULT_SERVER = "https://ntfy.sh"
        private const val FILE = "termulaa_push"
        private const val RECENT = 100
        private const val K_IDENTITY = "identity"
        private const val K_RECIPIENT = "recipient"
        private const val K_PUBLIC = "public_key"
        private const val K_ENDPOINT = "endpoint"
        private const val K_OWN_SERVER = "own_server"
        private const val K_ENABLED = "enabled"
        private const val K_SPEAK_DECISION = "speak_decision"
        private const val K_SPEAK_BLOCKER = "speak_blocker"
        private const val K_LAST_ID = "last_id"
        private const val K_RECENT = "recent_ids"
        private const val K_VOICE = "voice"
        private const val K_SPEAK_INFO = "speak_info"
        private const val K_RATE = "speech_rate"
        private const val K_VOLUME = "speech_volume"
        private const val K_PAUSE = "pause_music"
        private const val K_SPEAKER = "speak_on_speaker"
        private const val K_POPUP = "popup_mode"
        private const val K_POPUP_SECONDS = "popup_seconds"
        private const val K_GESTURE = "gesture_stop"
        private const val K_SPEAK_BODY = "speak_body"
        private const val K_AVAILABILITY = "call_availability"
        private const val K_CALL_INFO = "call_info"
        private const val K_CALL_DECISION = "call_decision"
        private const val K_CALL_BLOCKER = "call_blocker"
        private const val K_CALL_ALWAYS = "call_always"
        private const val K_CALL_NARRATE = "call_narrate"
        private const val K_CALL_ONLINE = "call_online_speech"
        private const val K_CALL_PAUSE = "call_pause_ms"
        private const val K_RECOGNITION = "call_recognition"
        private const val K_GOOGLE_KEY = "google_speech_key"
        private const val K_VOCABULARY = "call_vocabulary"
    }
}
