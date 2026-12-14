package com.debkosh.termulaa.speech

import android.Manifest
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.media.AudioFormat
import android.media.AudioRecord
import android.media.MediaRecorder
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.util.Log
import android.speech.RecognitionListener
import android.speech.RecognizerIntent
import android.speech.SpeechRecognizer
import androidx.core.content.ContextCompat
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.launch
import java.util.Locale

/** What an [Ear] tells the call. Called on the main thread. */
interface EarHost {
    /** A finished sentence. */
    fun heard(text: String)
    /** He started or stopped talking. */
    fun hearing(on: Boolean)
    /** Whether listening may go on now (not speaking, not muted). */
    fun mayListen(): Boolean
    /** Something to say in the app's voice: why a sentence was lost. */
    fun trouble(line: String)
    /** How loud the microphone is, in dBFS, a few times a second (recording engines only). */
    fun level(db: Double) {}
}

/** The call's listening half; [CallVoice] starts and pauses it around speech. Main thread. */
interface Ear {
    fun listen()
    /** Stops at once; words already said are still heard, if the ear can. */
    fun pause()
    fun close()
}

/** Android's own recognizer: online, or offline on the device. */
class AndroidEar(
    private val context: Context,
    private val onDevice: Boolean,
    private val pauseMillis: () -> Int,
    private val host: EarHost,
) : Ear {
    private val main = Handler(Looper.getMainLooper())
    private var listening = false
    private val recognizer: SpeechRecognizer? = when {
        onDevice && Build.VERSION.SDK_INT >= 31 && SpeechRecognizer.isOnDeviceRecognitionAvailable(context) ->
            SpeechRecognizer.createOnDeviceSpeechRecognizer(context)
        SpeechRecognizer.isRecognitionAvailable(context) -> SpeechRecognizer.createSpeechRecognizer(context)
        else -> null
    }?.apply { setRecognitionListener(Listener()) }

    override fun listen() {
        val r = recognizer ?: return
        if (listening || !host.mayListen()) return
        listening = true
        val pause = pauseMillis().toLong()
        val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH)
            .putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
            .putExtra(RecognizerIntent.EXTRA_LANGUAGE, Locale.getDefault().toLanguageTag())
            .putExtra(RecognizerIntent.EXTRA_PARTIAL_RESULTS, true)
            .putExtra(RecognizerIntent.EXTRA_PREFER_OFFLINE, onDevice)
            .putExtra(RecognizerIntent.EXTRA_SPEECH_INPUT_COMPLETE_SILENCE_LENGTH_MILLIS, pause)
            .putExtra(RecognizerIntent.EXTRA_SPEECH_INPUT_POSSIBLY_COMPLETE_SILENCE_LENGTH_MILLIS, pause)
        try {
            r.startListening(intent)
        } catch (_: Exception) {
            listening = false
        }
    }

    override fun pause() {
        main.removeCallbacksAndMessages(null)
        if (!listening) return
        listening = false
        host.hearing(false)
        try {
            recognizer?.cancel()
        } catch (_: Exception) {
        }
    }

    override fun close() {
        pause()
        recognizer?.destroy()
    }

    /** Listens again shortly: the recognizer needs a moment between sessions. */
    private fun again(delay: Long) {
        listening = false
        main.postDelayed({ listen() }, delay)
    }

    private inner class Listener : RecognitionListener {
        override fun onReadyForSpeech(params: Bundle?) {}
        override fun onBeginningOfSpeech() = host.hearing(true)
        override fun onRmsChanged(rmsdB: Float) {}
        override fun onBufferReceived(buffer: ByteArray?) {}
        override fun onEndOfSpeech() = host.hearing(false)
        override fun onPartialResults(partialResults: Bundle?) {}
        override fun onEvent(eventType: Int, params: Bundle?) {}

        override fun onError(error: Int) {
            host.hearing(false)
            if (!listening) return
            // No speech or no match: just listen on. Anything else: a breath first.
            again(if (error == SpeechRecognizer.ERROR_NO_MATCH || error == SpeechRecognizer.ERROR_SPEECH_TIMEOUT) 250 else 1000)
        }

        override fun onResults(results: Bundle?) {
            host.hearing(false)
            val text = results?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)?.firstOrNull()?.trim()
            again(250)
            if (!text.isNullOrEmpty()) host.heard(text)
        }
    }
}

/**
 * Records the microphone itself (16 kHz mono, the voice-communication source:
 * in a call Android routes that one to the call's microphone, earphones
 * included), cuts sentences with [Endpointer] at his pause, and has
 * [transcriber] turn each into text, in order. The last sentence is kept as
 * a WAV ([lastSentence]) so the test can play back what a call heard.
 */
class RecordingEar(
    private val context: Context,
    private val pauseMillis: () -> Int,
    private val transcriber: Transcriber,
    private val host: EarHost,
) : Ear {
    private val main = Handler(Looper.getMainLooper())
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val queue = Channel<ShortArray>(Channel.UNLIMITED)
    @Volatile private var running = false
    private var thread: Thread? = null
    private var record: AudioRecord? = null
    private var closed = false
    /** Times in a row the microphone stopped by itself; reset when he is heard. */
    private var failures = 0
    private var told = false

    init {
        scope.launch {
            for (pcm in queue) {
                try {
                    lastSentence(context).writeBytes(Wav.encode(pcm))
                } catch (_: java.io.IOException) {
                }
                val out = transcriber.transcribe(pcm)
                main.post {
                    out.onSuccess { if (it.isNotBlank()) host.heard(it) else host.trouble("That came through empty.") }
                        .onFailure { host.trouble("Not heard: ${it.message ?: "the recognizer failed"}.") }
                }
            }
        }
    }

    override fun listen() {
        if (closed || running || !host.mayListen()) return
        if (ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) != PackageManager.PERMISSION_GRANTED) {
            tell("The app may not use the microphone. Allow it in the phone's settings.")
            return
        }
        val r = try {
            val min = AudioRecord.getMinBufferSize(Wav.RATE, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT)
            AudioRecord(MediaRecorder.AudioSource.VOICE_COMMUNICATION, Wav.RATE, AudioFormat.CHANNEL_IN_MONO,
                AudioFormat.ENCODING_PCM_16BIT, maxOf(min, FRAME * 2 * 8))
        } catch (_: Exception) {
            null
        }
        if (r == null || r.state != AudioRecord.STATE_INITIALIZED) {
            r?.release()
            again("another app has it")
            return
        }
        record = r
        running = true
        val endpointer = Endpointer(FRAME_MILLIS, pauseMillis())
        thread = Thread({ loop(r, endpointer) }, "call-ear").apply { start() }
    }

    private fun loop(r: AudioRecord, endpointer: Endpointer) {
        var why = "it stopped"
        var loudest = -100.0
        var frames = 0
        var vad: VoiceDetector? = null
        try {
            vad = VoiceDetector(context.assets)
            r.startRecording()
            if (r.recordingState != AudioRecord.RECORDSTATE_RECORDING) {
                why = "it would not start"
                return
            }
            outer@ while (running) {
                val frame = ShortArray(FRAME)
                var got = 0
                while (got < FRAME && running) {
                    val n = r.read(frame, got, FRAME - got)
                    if (n <= 0) {
                        why = "it stopped with error $n"
                        break@outer
                    }
                    got += n
                }
                if (got < FRAME) break
                loudest = maxOf(loudest, Level.db(frame))
                if (++frames % LEVEL_FRAMES == 0) {
                    val db = loudest
                    main.post { host.level(db) }
                    loudest = -100.0
                }
                handle(endpointer.push(frame, vad.isSpeech(frame)))
            }
        } catch (e: Throwable) {
            why = "it failed: ${e.message ?: e.javaClass.simpleName}"
        } finally {
            vad?.close()
            // Still running means nobody paused it: the microphone stopped by itself.
            val byItself = running
            // Paused while he was talking: what he said so far still counts.
            handle(endpointer.flush())
            try {
                r.stop()
            } catch (_: Exception) {
            }
            r.release()
            if (byItself) {
                Log.w(TAG, "call microphone: $why")
                main.post {
                    if (record === r) {
                        running = false
                        record = null
                    }
                    again(why)
                }
            }
        }
    }

    /**
     * Opens the microphone again after it stopped by itself (the audio route
     * changed, or it was taken); after a few failures in a row, says so once.
     */
    private fun again(why: String) {
        if (closed) return
        failures++
        if (failures == 3) tell("The microphone keeps stopping: $why. Try Android online recognition.")
        main.removeCallbacks(retry)
        main.postDelayed(retry, if (failures < 3) 300L else 2000L)
    }

    private val retry = Runnable { listen() }

    private fun tell(line: String) {
        if (told) return
        told = true
        host.trouble(line)
    }

    private fun handle(e: Endpointer.Event?) {
        when (e) {
            null -> {}
            Endpointer.Event.Started -> main.post {
                failures = 0
                host.hearing(true)
            }
            Endpointer.Event.Dropped -> main.post { host.hearing(false) }
            is Endpointer.Event.Ended -> {
                main.post { host.hearing(false) }
                queue.trySend(e.pcm)
            }
        }
    }

    override fun pause() {
        if (!running) return
        running = false
        try {
            record?.stop()
        } catch (_: Exception) {
        }
        record = null
        thread = null
    }

    override fun close() {
        closed = true
        main.removeCallbacks(retry)
        pause()
        // Sentences already cut are still transcribed; then the consumer ends.
        queue.close()
    }

    companion object {
        private const val TAG = "termulaa"
        /** The last sentence any recording ear cut, as WAV. */
        fun lastSentence(context: Context) = java.io.File(context.cacheDir, "last-sentence.wav")

        const val FRAME_MILLIS = 32
        /** The level is reported every 160 ms. */
        private const val LEVEL_FRAMES = 5
        const val FRAME = VoiceDetector.WINDOW
    }
}
