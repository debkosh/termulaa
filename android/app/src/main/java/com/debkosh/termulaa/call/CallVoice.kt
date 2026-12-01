package com.debkosh.termulaa.call

import android.content.Context
import android.content.Intent
import android.media.AudioAttributes
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.speech.RecognitionListener
import android.speech.RecognizerIntent
import android.speech.SpeechRecognizer
import android.speech.tts.TextToSpeech
import android.speech.tts.UtteranceProgressListener
import com.debkosh.termulaa.push.PushStore
import java.util.Locale

/**
 * The call's voice: says lines with call audio, and between them listens with
 * an open mic, handing each finished sentence to [heard]. It never listens
 * while it speaks, so it does not hear itself. Main thread only.
 */
class CallVoice(
    private val context: Context,
    private val store: PushStore,
    private val heard: (String) -> Unit,
    private val hearing: (Boolean) -> Unit,
) {
    private val main = Handler(Looper.getMainLooper())
    private var tts: TextToSpeech? = null
    private var ttsReady = false
    private val pending = ArrayDeque<String>()
    private var speaking = false
    private var recognizer: SpeechRecognizer? = null
    private var listening = false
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
        if (SpeechRecognizer.isRecognitionAvailable(context)) {
            recognizer = SpeechRecognizer.createSpeechRecognizer(context).apply { setRecognitionListener(listener) }
        }
    }

    /** True when the phone has a speech recognizer at all. */
    val canHear: Boolean get() = recognizer != null

    /** Says [text] after anything already waiting; listening resumes after. */
    fun say(text: String) {
        if (!open || text.isBlank()) return
        pending.addLast(text)
        stopListening()
        if (!speaking) sayNext()
    }

    private fun sayNext() {
        val t = tts ?: return
        if (!ttsReady) return
        val text = pending.removeFirstOrNull()
        if (text == null) {
            speaking = false
            listen()
            return
        }
        speaking = true
        t.speak(text, TextToSpeech.QUEUE_FLUSH, Bundle(), "call-${System.nanoTime()}")
    }

    private fun spoken() {
        speaking = false
        sayNext()
    }

    fun listen() {
        val r = recognizer ?: return
        if (!open || muted || speaking || listening || pending.isNotEmpty()) return
        listening = true
        val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH)
            .putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
            .putExtra(RecognizerIntent.EXTRA_LANGUAGE, Locale.getDefault().toLanguageTag())
            .putExtra(RecognizerIntent.EXTRA_PARTIAL_RESULTS, true)
            .putExtra(RecognizerIntent.EXTRA_PREFER_OFFLINE, !store.callOnlineSpeech)
            .putExtra(RecognizerIntent.EXTRA_SPEECH_INPUT_COMPLETE_SILENCE_LENGTH_MILLIS, store.callPauseMillis.toLong())
            .putExtra(RecognizerIntent.EXTRA_SPEECH_INPUT_POSSIBLY_COMPLETE_SILENCE_LENGTH_MILLIS, store.callPauseMillis.toLong())
        try {
            r.startListening(intent)
        } catch (_: Exception) {
            listening = false
        }
    }

    private fun stopListening() {
        if (!listening) return
        listening = false
        hearing(false)
        try {
            recognizer?.cancel()
        } catch (_: Exception) {
        }
    }

    /** Listens again shortly: the recognizer needs a moment between sessions. */
    private fun again() {
        listening = false
        main.postDelayed({ listen() }, 250)
    }

    private val listener = object : RecognitionListener {
        override fun onReadyForSpeech(params: Bundle?) {}
        override fun onBeginningOfSpeech() = hearing(true)
        override fun onRmsChanged(rmsdB: Float) {}
        override fun onBufferReceived(buffer: ByteArray?) {}
        override fun onEndOfSpeech() = hearing(false)
        override fun onPartialResults(partialResults: Bundle?) {}
        override fun onEvent(eventType: Int, params: Bundle?) {}

        override fun onError(error: Int) {
            hearing(false)
            if (!listening) return
            // No speech or no match: just listen on. Anything else: a breath first.
            if (error == SpeechRecognizer.ERROR_NO_MATCH || error == SpeechRecognizer.ERROR_SPEECH_TIMEOUT) again()
            else {
                listening = false
                main.postDelayed({ listen() }, 1000)
            }
        }

        override fun onResults(results: Bundle?) {
            hearing(false)
            val text = results?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)?.firstOrNull()?.trim()
            again()
            if (!text.isNullOrEmpty()) heard(text)
        }
    }

    fun stop() {
        open = false
        pending.clear()
        stopListening()
        main.removeCallbacksAndMessages(null)
        recognizer?.destroy()
        recognizer = null
        tts?.stop()
        tts?.shutdown()
        tts = null
        speaking = false
    }
}
