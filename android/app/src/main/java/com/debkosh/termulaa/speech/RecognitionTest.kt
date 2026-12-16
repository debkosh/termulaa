package com.debkosh.termulaa.speech

import android.content.Context
import android.media.AudioManager
import android.media.ToneGenerator
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull

/**
 * Settings > Calls, "Test recognition": hears one sentence and shows what each
 * engine made of it. Android's recognizers record for themselves, so with one
 * of those chosen only it is tried; otherwise the sentence is recorded once
 * and given to every recording engine that is ready. Main thread.
 */
class RecognitionTest(private val context: Context, private val ears: Ears) {

    data class Line(val engine: String, val text: String, val millis: Long? = null)
    data class Status(
        val running: Boolean = false,
        val doing: String = "",
        val lines: List<Line> = emptyList(),
        /** The microphone's level now and the loudest so far, in dBFS, while recording. */
        val level: Double? = null,
        val loudest: Double? = null,
    )

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)
    private val _status = MutableStateFlow(Status())
    val status: StateFlow<Status> = _status
    private var job: Job? = null
    private var ear: Ear? = null

    fun start(chosen: Recognition, machine: String?) {
        if (job?.isActive == true) return
        _status.value = Status(running = true, doing = "Listening: say one sentence")
        job = scope.launch {
            try {
                if (chosen.records) recorded(chosen, machine) else live(chosen)
            } finally {
                ear?.close()
                ear = null
                _status.value = _status.value.copy(running = false, doing = "", level = null)
            }
        }
    }

    fun stop() {
        job?.cancel()
    }

    private fun host(onHeard: (String) -> Unit, onTrouble: (String) -> Unit) = object : EarHost {
        override fun heard(text: String) = onHeard(text)
        override fun hearing(on: Boolean) {
            _status.value = _status.value.copy(doing = if (on) "Hearing you" else "Listening: say one sentence")
        }
        override fun mayListen() = true
        override fun trouble(line: String) = onTrouble(line)
        override fun level(db: Double) {
            val s = _status.value
            _status.value = s.copy(level = db, loudest = maxOf(db, s.loudest ?: -100.0))
        }
    }

    private suspend fun live(r: Recognition) {
        val got = CompletableDeferred<Result<String>>()
        val start = System.currentTimeMillis()
        ear = ears.make(r, null, host({ got.complete(Result.success(it)) }, { got.complete(Result.failure(Exception(it))) }))
            .also { it.listen() }
        val out = withTimeoutOrNull(LISTEN_MILLIS) { got.await() }
        add(Line(r.label, out?.fold({ it }, { it.message ?: "failed" }) ?: "nothing heard",
            System.currentTimeMillis() - start))
    }

    private suspend fun recorded(chosen: Recognition, machine: String?) {
        val pcm = CompletableDeferred<ShortArray>()
        val capture = Transcriber { p -> pcm.complete(p); Result.success("(recorded)") }
        // A short tone says the microphone is open, as Android's recognizer does; it ends before recording starts.
        try {
            val tone = ToneGenerator(AudioManager.STREAM_MUSIC, 80)
            tone.startTone(ToneGenerator.TONE_PROP_BEEP, 150)
            delay(300)
            tone.release()
        } catch (_: RuntimeException) {
        }
        ear = RecordingEar(context, { ears.pauseMillis }, capture, host({}, { add(Line("Microphone", it)) }))
            .also { it.listen() }
        val sentence = withTimeoutOrNull(LISTEN_MILLIS) { pcm.await() }
        ear?.close()
        ear = null
        if (sentence == null) return add(Line("Microphone",
            "nothing heard; the loudest sound was ${"%.0f".format(_status.value.loudest ?: -100.0)} dB"))
        val engines = listOf(chosen) + Recognition.entries.filter { it.records && it != chosen }
        for (r in engines) {
            val t = ears.transcriber(r, machine)
            if (t == null) {
                add(Line(r.label, notReady(r, machine)))
                continue
            }
            _status.value = _status.value.copy(doing = "${r.label} is transcribing")
            val start = System.currentTimeMillis()
            val out = t.transcribe(sentence)
            add(Line(r.label, out.fold({ it.ifBlank { "(nothing)" } }, { it.message ?: "failed" }),
                System.currentTimeMillis() - start))
        }
    }

    private fun notReady(r: Recognition, machine: String?): String = when (r) {
        Recognition.WHISPER_PHONE -> "not downloaded"
        Recognition.WHISPER_MAC -> if (machine == null) "no session has said where it runs yet" else "not ready"
        Recognition.GOOGLE_CLOUD -> "no API key"
        else -> "not ready"
    }

    private fun add(line: Line) {
        _status.value = _status.value.copy(lines = _status.value.lines + line)
    }

    companion object {
        private const val LISTEN_MILLIS = 20_000L
    }
}
