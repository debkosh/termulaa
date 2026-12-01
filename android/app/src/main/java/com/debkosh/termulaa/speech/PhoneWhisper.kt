package com.debkosh.termulaa.speech

import android.content.Context
import com.k2fsa.sherpa.onnx.OfflineModelConfig
import com.k2fsa.sherpa.onnx.OfflineRecognizer
import com.k2fsa.sherpa.onnx.OfflineRecognizerConfig
import com.k2fsa.sherpa.onnx.OfflineWhisperModelConfig
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.File
import java.io.IOException
import java.security.MessageDigest
import java.util.concurrent.TimeUnit

/**
 * Whisper on the phone: the multilingual base model (int8, sherpa-onnx's
 * export, about 160 MB), downloaded to the app's files on first use, run by
 * sherpa-onnx. It takes no prompt, so his word list does not reach it.
 */
class PhoneWhisper(context: Context, private val scope: CoroutineScope) : Transcriber {

    private class Part(val name: String, val bytes: Long, val sha256: String)

    sealed class State {
        object Missing : State()
        data class Downloading(val percent: Int) : State()
        object Ready : State()
        data class Failed(val why: String) : State()
    }

    private val dir = File(context.filesDir, "whisper-base")
    private val _state = MutableStateFlow(if (complete()) State.Ready else State.Missing)
    val state: StateFlow<State> = _state
    val ready: Boolean get() = _state.value == State.Ready

    private var download: Job? = null
    private val lock = Mutex()
    private var recognizer: OfflineRecognizer? = null

    private fun complete(): Boolean = PARTS.all { File(dir, it.name).length() == it.bytes }

    /** Starts the download unless it is there or on its way. */
    @Synchronized
    fun fetch() {
        if (ready || download?.isActive == true) return
        _state.value = State.Downloading(0)
        download = scope.launch(Dispatchers.IO) {
            _state.value = try {
                fetchAll()
                State.Ready
            } catch (e: Exception) {
                State.Failed(e.message ?: "download failed")
            }
        }
    }

    private fun fetchAll() {
        dir.mkdirs()
        val total = PARTS.sumOf { it.bytes }
        var done = 0L
        val http = OkHttpClient.Builder().connectTimeout(15, TimeUnit.SECONDS).readTimeout(60, TimeUnit.SECONDS).build()
        for (p in PARTS) {
            val dst = File(dir, p.name)
            if (dst.length() == p.bytes) {
                done += p.bytes
                continue
            }
            val part = File(dir, p.name + ".part")
            val md = MessageDigest.getInstance("SHA-256")
            http.newCall(Request.Builder().url(BASE + p.name).build()).execute().use { resp ->
                if (!resp.isSuccessful) throw IOException("download: HTTP ${resp.code}")
                val src = resp.body?.byteStream() ?: throw IOException("download: no body")
                part.outputStream().use { out ->
                    val buf = ByteArray(1 shl 16)
                    var last = -1
                    while (true) {
                        val n = src.read(buf)
                        if (n < 0) break
                        out.write(buf, 0, n)
                        md.update(buf, 0, n)
                        done += n
                        val pct = (done * 100 / total).toInt()
                        if (pct != last) {
                            _state.value = State.Downloading(pct)
                            last = pct
                        }
                    }
                }
            }
            val sum = md.digest().joinToString("") { "%02x".format(it) }
            if (part.length() != p.bytes || sum != p.sha256) {
                part.delete()
                throw IOException("download: ${p.name} arrived damaged")
            }
            if (!part.renameTo(dst)) throw IOException("download: could not save ${p.name}")
        }
    }

    override suspend fun transcribe(pcm: ShortArray): Result<String> = withContext(Dispatchers.Default) {
        if (!ready) return@withContext Result.failure(IOException("Whisper is not on the phone yet"))
        lock.withLock {
            try {
                val r = recognizer ?: load().also { recognizer = it }
                val stream = r.createStream()
                try {
                    stream.acceptWaveform(Wav.floats(pcm), Wav.RATE)
                    r.decode(stream)
                    Result.success(r.getResult(stream).text.trim())
                } finally {
                    stream.release()
                }
            } catch (e: Throwable) {
                Result.failure(IOException("Whisper on the phone failed"))
            }
        }
    }

    private fun load(): OfflineRecognizer = OfflineRecognizer(
        null,
        OfflineRecognizerConfig(
            modelConfig = OfflineModelConfig(
                whisper = OfflineWhisperModelConfig(
                    encoder = File(dir, PARTS[0].name).path,
                    decoder = File(dir, PARTS[1].name).path,
                    language = "en",
                    task = "transcribe",
                ),
                tokens = File(dir, PARTS[2].name).path,
                modelType = "whisper",
                numThreads = 4,
            ),
        ),
    )

    /** Frees the model's memory; it loads again on the next sentence. */
    suspend fun unload() = lock.withLock {
        recognizer?.release()
        recognizer = null
    }

    companion object {
        private const val BASE = "https://huggingface.co/csukuangfj/sherpa-onnx-whisper-base/resolve/main/"
        private val PARTS = listOf(
            Part("base-encoder.int8.onnx", 29_120_534, "0b8fb1304b6109976038efff5ace81720e00386f3ff6b54ee8c75291ca0a1e11"),
            Part("base-decoder.int8.onnx", 130_672_026, "9759d217388a01b3a4c7c15533201067b48ae819c4daafc8624e64b9409dc02d"),
            Part("base-tokens.txt", 816_730, "b34b360dbb493e781e479794586d661700670d65564001f23024971d1f2fa126"),
        )
    }
}
