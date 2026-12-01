package com.debkosh.termulaa.speech

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Test
import java.nio.ByteBuffer
import java.nio.ByteOrder

class WavTest {
    @Test
    fun `a wav header names 16 kHz mono 16-bit and the data follows little-endian`() {
        val pcm = shortArrayOf(1, -2, 0x1234, Short.MIN_VALUE)
        val wav = Wav.encode(pcm)
        assertEquals(44 + 8, wav.size)
        val b = ByteBuffer.wrap(wav).order(ByteOrder.LITTLE_ENDIAN)
        assertEquals("RIFF", String(wav, 0, 4))
        assertEquals(36 + 8, b.getInt(4))
        assertEquals("WAVE", String(wav, 8, 4))
        assertEquals("fmt ", String(wav, 12, 4))
        assertEquals(16, b.getInt(16))
        assertEquals(1, b.getShort(20).toInt()) // PCM
        assertEquals(1, b.getShort(22).toInt()) // mono
        assertEquals(16_000, b.getInt(24))
        assertEquals(32_000, b.getInt(28)) // bytes per second
        assertEquals(2, b.getShort(32).toInt())
        assertEquals(16, b.getShort(34).toInt())
        assertEquals("data", String(wav, 36, 4))
        assertEquals(8, b.getInt(40))
        assertArrayEquals(byteArrayOf(1, 0, -2, -1, 0x34, 0x12, 0, -128), wav.copyOfRange(44, 52))
        assertArrayEquals(wav.copyOfRange(44, 52), Wav.pcmBytes(pcm))
    }

    @Test
    fun `floats are scaled to -1 to 1`() {
        assertArrayEquals(floatArrayOf(-1f, 0f, 0.5f), Wav.floats(shortArrayOf(Short.MIN_VALUE, 0, 16384)), 0f)
    }
}
