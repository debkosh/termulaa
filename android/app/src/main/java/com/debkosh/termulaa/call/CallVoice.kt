package com.debkosh.termulaa.call

import android.content.Context
import android.media.AudioAttributes
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.speech.tts.TextToSpeech
import android.speech.tts.UtteranceProgressListener
import com.debkosh.termulaa.push.PushStore
import com.debkosh.termulaa.speech.Ear
import com.debkosh.termulaa.speech.EarHost

/**
 * The call's voice: says lines with call audio, and between them listens with
 * an open mic (an [Ear]), handing each finished sentence to [heard]. It never
 * listens while it speaks, so it does not hear itself. Main thread only.
 */
class CallVoice(
    private val context: Context,
    private val store: PushStore,
    private val heard: (String) -> Unit,
    private val hearing: (Boolean) -> Unit,
    /** The listening half, chosen by the Recognition setting. */
    private val makeEar: (EarHost) -> Ear,
) {
    private val main = Handler(Looper.getMainLooper())
    private var tts: TextToSpeech? = null
    private var ttsReady = false
    private class Utterance(val text: String, val app: Boolean)
    private val pending = ArrayDeque<Utterance>()
    private var sessionVoice: android.speech.tts.Voice? = null
    private var appVoice: android.speech.tts.Voice? = null
    private var speaking = false
    private var ear: Ear? = null
    private var open = false

    /** Whether the mic is muted by him. */
    var muted = false
        set(v) {
            field = v
            if (v) stopListening() else listen()
        }

    val isSpeaking: Boolean get() = speaking || pending.isNotEmpty()

    fun start() {
        open = true
        tts = TextToSpeech(context) { status ->
            main.post {
                ttsReady = status == TextToSpeech.SUCCESS
                tts?.setAudioAttributes(
                    AudioAttributes.Builder()
                        .setUsage(AudioAttributes.USAGE_VOICE_COMMUNICATION)
                        .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                        .build(),
                )
                store.voice?.let { name -> tts?.voices?.firstOrNull { it.name == name }?.let { tts?.voice = it } }
                pickVoices()
                tts?.setSpeechRate(store.speechRate)
                tts?.setOnUtteranceProgressListener(object : UtteranceProgressListener() {
                    override fun onStart(id: String?) {}
                    override fun onDone(id: String?) { main.post { spoken() } }
                    @Deprecated("Deprecated in Java")
                    override fun onError(id: String?) { main.post { spoken() } }
                })
                if (!ttsReady) pending.clear()
                sayNext()
            }
        }
        ear = makeEar(object : EarHost {
            override fun heard(text: String) = this@CallVoice.heard(text)
            override fun hearing(on: Boolean) = this@CallVoice.hearing(on)
            override fun mayListen() = open && !muted && !speaking && pending.isEmpty()
            override fun trouble(line: String) = say(line, app = true)
        })
    }

    /**
     * The session speaks in his chosen voice; the app's own lines ("sent: …",
     * "are you still there?") in another voice of the same language, so the
     * two are never confused. Without a second voice, a higher pitch.
     */
    private fun pickVoices() {
        val t = tts ?: return
        val mine = try { t.voice } catch (_: Exception) { null }
        sessionVoice = mine
        val lang = mine?.locale?.language ?: java.util.Locale.getDefault().language
        appVoice = try {
            t.voices?.filter {
                it.locale.language == lang && it.name != mine?.name && !it.isNetworkConnectionRequired &&
                    android.speech.tts.TextToSpeech.Engine.KEY_FEATURE_NOT_INSTALLED !in it.features
            }?.sortedBy { it.name }?.let { vs ->
                // Prefer a different country's accent, which is easiest to tell apart.
                vs.firstOrNull { it.locale.country != mine?.locale?.country } ?: vs.firstOrNull()
            }
        } catch (_: Exception) {
            null
        }
    }

    /** Says [text] after anything already waiting; listening resumes after. [app] is the app's own voice. */
    fun say(text: String, app: Boolean = false) {
        if (!open || text.isBlank()) return
        pending.addLast(Utterance(text, app))
        stopListening()
        if (!speaking) sayNext()
    }

    private fun sayNext() {
        val t = tts ?: return
        if (!ttsReady) return
        val u = pending.removeFirstOrNull()
        if (u == null) {
            speaking = false
            listen()
            return
        }
        speaking = true
        val v = if (u.app) appVoice else sessionVoice
        try {
            if (v != null) t.voice = v
        } catch (_: Exception) {
        }
        t.setPitch(if (u.app && appVoice == null) 1.35f else 1f)
        t.speak(u.text, TextToSpeech.QUEUE_FLUSH, Bundle(), "call-${System.nanoTime()}")
    }

    private fun spoken() {
        speaking = false
        sayNext()
    }

    fun listen() {
        if (!open || muted || speaking || pending.isNotEmpty()) return
        ear?.listen()
    }

    private fun stopListening() {
        ear?.pause()
    }

    fun stop() {
        open = false
        pending.clear()
        stopListening()
        main.removeCallbacksAndMessages(null)
        ear?.close()
        ear = null
        tts?.stop()
        tts?.shutdown()
        tts = null
        speaking = false
    }
}
