package com.debkosh.termulaa.speech

import android.content.res.AssetManager
import com.k2fsa.sherpa.onnx.SileroVadModelConfig
import com.k2fsa.sherpa.onnx.Vad
import com.k2fsa.sherpa.onnx.VadModelConfig

/**
 * Speech or not, one 32 ms frame (512 samples at 16 kHz) at a time, by the
 * Silero voice model (assets/silero_vad.onnx, run by sherpa-onnx). Loudness
 * cannot tell a voice from a fan or a street a few decibels quieter; the
 * model can. Not thread safe: one per recording thread, then [close].
 */
class VoiceDetector(assets: AssetManager) {
    private val vad = Vad(
        assets,
        VadModelConfig(
            sileroVadModelConfig = SileroVadModelConfig(model = MODEL, threshold = THRESHOLD, windowSize = WINDOW),
            sampleRate = Wav.RATE,
            numThreads = 1,
        ),
    )

    fun isSpeech(frame: ShortArray): Boolean = vad.compute(Wav.floats(frame)) > THRESHOLD

    fun close() = vad.release()

    companion object {
        private const val MODEL = "silero_vad.onnx"
        private const val THRESHOLD = 0.5f
        /** Silero's window at 16 kHz; the recorder's frame is this size. */
        const val WINDOW = 512
    }
}
