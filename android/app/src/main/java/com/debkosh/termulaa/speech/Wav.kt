package com.debkosh.termulaa.speech

import java.nio.ByteBuffer
import java.nio.ByteOrder

/** 16-bit mono PCM as a WAV file, and as little-endian bytes, as the recognizers take it. */
object Wav {
    const val RATE = 16_000

    fun pcmBytes(pcm: ShortArray): ByteArray {
        val b = ByteBuffer.allocate(pcm.size * 2).order(ByteOrder.LITTLE_ENDIAN)
        pcm.forEach { b.putShort(it) }
        return b.array()
    }

    fun encode(pcm: ShortArray, rate: Int = RATE): ByteArray {
        val data = pcm.size * 2
        val b = ByteBuffer.allocate(44 + data).order(ByteOrder.LITTLE_ENDIAN)
        b.put("RIFF".toByteArray()).putInt(36 + data).put("WAVE".toByteArray())
        b.put("fmt ".toByteArray()).putInt(16).putShort(1).putShort(1)
            .putInt(rate).putInt(rate * 2).putShort(2).putShort(16)
        b.put("data".toByteArray()).putInt(data)
        pcm.forEach { b.putShort(it) }
        return b.array()
    }

    /** -1..1 floats, as sherpa-onnx takes them. */
    fun floats(pcm: ShortArray): FloatArray = FloatArray(pcm.size) { pcm[it] / 32768f }
}
