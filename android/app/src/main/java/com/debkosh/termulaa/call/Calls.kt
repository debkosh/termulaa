package com.debkosh.termulaa.call

import android.Manifest
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.telecom.CallAudioState
import android.telecom.DisconnectCause
import android.telecom.TelecomManager
import androidx.core.content.ContextCompat
import com.debkosh.termulaa.data.Reply
import com.debkosh.termulaa.push.Address
import com.debkosh.termulaa.push.Avatar
import com.debkosh.termulaa.push.History
import com.debkosh.termulaa.push.HistoryEntry
import com.debkosh.termulaa.push.PushMessage
import com.debkosh.termulaa.push.PushStore
import com.debkosh.termulaa.push.Speaker
import com.debkosh.termulaa.speech.Ears
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking

/** One line said in a call: by the session, or by him. */
data class CallLine(val mine: Boolean, val text: String)

data class CallState(
    val sender: String,
    val outgoing: Boolean,
    val ringing: Boolean,
    /** Epoch millis it connected; 0 while ringing. */
    val since: Long = 0,
    val lines: List<CallLine> = emptyList(),
    val muted: Boolean = false,
    val onSpeaker: Boolean = false,
    /** He is talking right now. */
    val hearing: Boolean = false,
    /** What the app is doing, shown under the name. */
    val doing: String = "",
)

/**
 * Session calls (docs/call.md). Sessions only notify; his availability turns
 * a notification into a call, which rings (or connects by itself). Once up,
 * the message is said, the phone listens, and what he says is said to the
 * session through its machine. The session answers with notifications, said in the
 * call. Either side ends it with a bye. One call at a time: another session's
 * message while he is on a call stays a notification. Main thread only,
 * except [offer].
 */
class Calls(
    private val context: Context,
    private val store: PushStore,
    private val history: History,
    private val replier: Replier,
    private val speaker: Speaker,
    private val ears: Ears,
    /** Shows a message as an ordinary notification: missed, declined, or a call Android refused. */
    private val voicemail: (PushMessage) -> Unit,
) {
    private val main = Handler(Looper.getMainLooper())
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)
    private val telecom = context.getSystemService(Context.TELECOM_SERVICE) as TelecomManager
    private val nm = context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
    private val ui = CallNotifications(context)

    private val _state = MutableStateFlow<CallState?>(null)
    val state: StateFlow<CallState?> = _state

    private var connection: CallConnectionService.SessionConnection? = null
    private var message: PushMessage? = null
    private var address: Address? = null
    private var voice: CallVoice? = null

    /** The session was told that he is on a call, and is to be told when he hangs up. */
    private var told = false

    val inCall: Boolean get() = _state.value != null

    /**
     * Takes [m] if a call is the way to give it: said in the call that is up
     * with its sender, or rung as a new call. False leaves it a notification.
     * Any thread but the main one: it may ask the session's machine.
     */
    fun offer(m: PushMessage, fresh: Boolean): Boolean {
        val sender = m.from?.takeIf { it.isNotBlank() } ?: "termulaa"
        val now = _state.value
        if (now != null) {
            val same = now.sender == sender || m.answerTo?.let { address?.same(it) } == true
            if (!same || now.ringing) return false
            main.post { deliver(m) }
            return true
        }
        if (!fresh || !wants(m)) return false
        val to = m.answerTo ?: return false
        // Its machine knows whether it can be answered, and whether it waits. One whose
        // termulaa keeps no list is answered in its terminal.
        val agent = runBlocking { replier.agent(to) }
        if (!(agent?.can_reply ?: (to.reply.isEmpty() && to.pane.isNotEmpty()))) return false
        main.post { ring(sender, m, to.copy(reply = agent?.reply ?: to.reply)) }
        return true
    }

    /** Whether [m] should ring now: he is available for its level, and nothing stops a call. */
    fun wants(m: PushMessage): Boolean =
        store.availability != PushStore.Availability.OFF &&
            store.callsLevel(m.level) &&
            m.answerTo != null &&
            (store.callAlways || speaker.earphones()) &&
            nm.currentInterruptionFilter <= NotificationManager.INTERRUPTION_FILTER_ALL &&
            canListen() && permitted()

    fun canListen(): Boolean =
        ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED

    private fun permitted(): Boolean = try {
        CallConnectionService.register(context)
        telecom.isIncomingCallPermitted(CallConnectionService.handle(context))
    } catch (_: Exception) {
        false
    }

    private fun ring(sender: String, m: PushMessage, to: Address) {
        if (_state.value != null) return voicemail(m)
        message = m
        address = to
        _state.value = CallState(sender, outgoing = false, ringing = true, doing = "Ringing")
        try {
            telecom.addNewIncomingCall(CallConnectionService.handle(context), Bundle().apply {
                putParcelable(TelecomManager.EXTRA_INCOMING_CALL_ADDRESS, CallConnectionService.address(sender))
            })
        } catch (_: Exception) {
            return failed()
        }
        main.postDelayed(ringTimeout, RING_MILLIS)
    }

    /**
     * Calls a session: he starts it, from its messages. Null when it is
     * calling, else why not. A self-managed account needs MANAGE_OWN_CALLS
     * (granted at install), not CALL_PHONE.
     */
    @android.annotation.SuppressLint("MissingPermission")
    fun call(sender: String, to: Address): String? {
        if (_state.value != null) return "Already in a call"
        if (!canListen()) return "Allow the microphone first"
        address = to
        message = null
        _state.value = CallState(sender, outgoing = true, ringing = true, doing = "Calling")
        return try {
            CallConnectionService.register(context)
            telecom.placeCall(CallConnectionService.address(sender), Bundle().apply {
                putParcelable(TelecomManager.EXTRA_PHONE_ACCOUNT_HANDLE, CallConnectionService.handle(context))
            })
            null
        } catch (e: Exception) {
            _state.value = null
            "Android refused the call"
        }
    }

    // ── Android's side (CallConnectionService) ─────────────────────────────

    fun connected(c: CallConnectionService.SessionConnection, outgoing: Boolean) {
        val s = _state.value ?: run {
            c.end(DisconnectCause.CANCELED)
            return
        }
        connection = c
        c.setAddress(CallConnectionService.address(s.sender), TelecomManager.PRESENTATION_ALLOWED)
        c.setCallerDisplayName(Avatar.name(s.sender), TelecomManager.PRESENTATION_ALLOWED)
        if (outgoing) {
            c.setActive()
            begin()
        } else if (store.availability == PushStore.Availability.CONNECT) {
            main.post { answer(); openScreen() }
        }
    }

    fun failed() {
        main.removeCallbacks(ringTimeout)
        val m = message
        clear()
        if (m != null) voicemail(m)
    }

    fun showRinging() {
        val s = _state.value ?: return
        ui.ringing(s.sender)
    }

    fun answer() {
        val s = _state.value ?: return
        if (!s.ringing || s.outgoing) return
        main.removeCallbacks(ringTimeout)
        ui.stopRinging()
        connection?.setActive()
        begin()
    }

    fun decline() {
        val s = _state.value ?: return
        if (!s.ringing) return hangUp()
        main.removeCallbacks(ringTimeout)
        connection?.end(DisconnectCause.REJECTED)
        missed("Declined call")
    }

    private val ringTimeout = Runnable {
        connection?.end(DisconnectCause.MISSED)
        missed("Missed call")
    }

    private fun missed(what: String) {
        val s = _state.value
        val m = message
        ui.stopRinging()
        clear()
        if (s != null) log(s.sender, what)
        if (m != null) voicemail(m)
    }

    fun audioChanged(state: CallAudioState?) {
        val s = _state.value ?: return
        _state.value = s.copy(onSpeaker = state?.route == CallAudioState.ROUTE_SPEAKER, muted = state?.isMuted ?: s.muted)
    }

    // ── the call ───────────────────────────────────────────────────────────

    private fun begin() {
        val s = _state.value ?: return
        _state.value = s.copy(ringing = false, since = System.currentTimeMillis(), doing = "Connected")
        CallService.start(context)
        if (!speaker.earphones()) {
            @Suppress("DEPRECATION")
            connection?.setAudioRoute(CallAudioState.ROUTE_SPEAKER)
        }
        speaker.stop()
        val (recognition, note) = ears.usable()
        val machine = address?.machine
        val v = CallVoice(context, store, heard = ::heard, hearing = { h -> update { it.copy(hearing = h) } }) { host ->
            ears.make(recognition, machine, host)
        }
        voice = v
        v.start()
        // One that waits takes the first thing it is told for the answer, so that is what he says.
        told = address?.reply != Reply.WAIT
        if (told) tell(if (s.outgoing) CallText::calling else CallText::answered)
        if (s.outgoing) {
            if (store.callNarrate) v.say("Calling ${Avatar.name(s.sender)}.", app = true)
        } else {
            message?.let { m -> say(Speaker.line(Avatar.name(s.sender), m.title ?: "", m.body, withBody = true)) }
        }
        note?.let { v.say(it, app = true) }
        quiet()
    }

    private fun deliver(m: PushMessage) {
        val s = _state.value ?: return voicemail(m)
        val text = listOfNotNull(m.title, m.body?.takeIf { it.isNotBlank() }).joinToString(". ")
        say(Speaker.speakable(text))
        quiet()
    }

    private fun say(text: String) {
        update { it.copy(lines = it.lines + CallLine(false, text), doing = "") }
        voice?.say(text)
    }

    /** What he said, as the ear made it out. */
    internal fun heard(text: String) {
        val s = _state.value ?: return
        val to = address ?: return
        quiet()
        if (isBye(text)) {
            update { it.copy(lines = it.lines + CallLine(true, text)) }
            voice?.say("Bye.", app = true)
            main.postDelayed({ hangUp() }, 1500)
            return
        }
        update { it.copy(lines = it.lines + CallLine(true, text), doing = "Sending") }
        record("mine", s.sender, text, HistoryEntry.MINE)
        scope.launch {
            val sent = replier.send(to) { "[voice] $text" }
            update { it.copy(doing = sent.problem?.let { why -> "Not sent: $why" } ?: if (sent.later) "Kept" else "Sent") }
            when {
                sent.problem != null -> voice?.say("Not sent: ${sent.problem}.", app = true)
                sent.later -> voice?.say("It hears that when it asks again.", app = true)
                // What it understood, so a mishearing is caught while the session works.
                store.callNarrate -> voice?.say("Sent: $text", app = true)
            }
        }
    }

    private fun tell(line: (who: String) -> String) {
        val to = address ?: return
        scope.launch {
            val err = replier.send(to) { line(replier.caller()) }.problem
            if (err != null) {
                update { it.copy(doing = "Not sent: $err") }
                voice?.say("I could not reach the session: $err.", app = true)
            }
        }
    }

    fun toggleMute() {
        val s = _state.value ?: return
        val muted = !s.muted
        voice?.muted = muted
        update { it.copy(muted = muted) }
    }

    @Suppress("DEPRECATION")
    fun toggleSpeaker() {
        val s = _state.value ?: return
        connection?.setAudioRoute(if (s.onSpeaker) CallAudioState.ROUTE_WIRED_OR_EARPIECE else CallAudioState.ROUTE_SPEAKER)
        update { it.copy(onSpeaker = !s.onSpeaker) }
    }

    /** Ends the call, from either side; a ringing call is declined. */
    fun hangUp() {
        val s = _state.value ?: return
        if (s.ringing && !s.outgoing) return decline()
        main.removeCallbacks(ringTimeout)
        if (!s.ringing) {
            val to = address
            // Not when it waits by now: that would be its answer.
            if (told && to != null) scope.launch {
                if (replier.agent(to)?.reply != Reply.WAIT) replier.send(to) { CallText.ended(replier.caller()) }
            }
            val mins = ((System.currentTimeMillis() - s.since) / 60_000).toInt()
            log(s.sender, (if (s.outgoing) "Outgoing call" else "Incoming call") +
                if (mins < 1) ", under a minute" else ", $mins min")
        }
        connection?.end(DisconnectCause.LOCAL)
        clear()
    }

    private fun clear() {
        main.removeCallbacks(silence)
        main.removeCallbacks(stillThere)
        voice?.stop()
        voice = null
        scope.launch { ears.phoneWhisper.unload() }
        ui.stopRinging()
        CallService.stop(context)
        connection = null
        message = null
        _state.value = null
    }

    private fun log(sender: String, what: String) = record("call", sender, what, HistoryEntry.CALL)

    private fun record(id: String, sender: String, title: String, kind: String) {
        val now = System.currentTimeMillis()
        history.add(HistoryEntry(id = "$id-$now", at = now / 1000, level = "info", from = sender, title = title,
            machine = address?.machine.orEmpty(), key = address?.id.orEmpty(), pane = address?.pane.orEmpty(),
            reply = address?.reply.orEmpty(), kind = kind))
    }

    // Two minutes with nothing said by either side: "are you still there?",
    // then half a minute more and it hangs up, as a person would.
    private val silence = Runnable {
        voice?.say("Are you still there?", app = true)
        main.postDelayed(stillThere, 30_000)
    }
    private val stillThere = Runnable { hangUp() }

    private fun quiet() {
        main.removeCallbacks(silence)
        main.removeCallbacks(stillThere)
        main.postDelayed(silence, 120_000)
    }

    private fun openScreen() {
        // Over other apps is allowed when he gave "Display over other apps".
        if (!Settings.canDrawOverlays(context)) return
        try {
            context.startActivity(Intent(context, CallActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        } catch (_: Exception) {
        }
    }

    private inline fun update(f: (CallState) -> CallState) {
        _state.value?.let { _state.value = f(it) }
    }

    companion object {
        const val RING_MILLIS = 30_000L
        private val BYE = Regex("^(ok|okay|alright|thanks|thank you)? ?(bye|bye bye|goodbye|good bye|hang up|that's all|that is all)( for now| now| then)?$")

        /** "Okay, bye-bye!" and the like end the call; punctuation and dashes do not matter. */
        fun isBye(text: String): Boolean =
            BYE.matches(text.lowercase().replace(Regex("[^a-z' ]+"), " ").replace(Regex("\\s+"), " ").trim())
    }
}
