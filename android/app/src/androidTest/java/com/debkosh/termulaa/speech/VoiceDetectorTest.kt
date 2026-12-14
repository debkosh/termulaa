package com.debkosh.termulaa.speech

import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.Random

/**
 * The recorder's voice detector with the endpointer, on a real recorded
 * sentence: it must end the sentence over a quiet room and over a loud one
 * (his phone's room sat at -25 dB, which loudness took for speech forever).
 */
@RunWith(AndroidJUnit4::class)
class VoiceDetectorTest {
    private val inst = InstrumentationRegistry.getInstrumentation()
    private val vad = VoiceDetector(inst.targetContext.assets)

    @After fun tearDown() = vad.close()

    private fun voice(): ShortArray {
        val b = inst.context.assets.open("rishi-sample.wav").readBytes()
        val buf = ByteBuffer.wrap(b).order(ByteOrder.LITTLE_ENDIAN)
        var at = 12
        while (String(b, at, 4) != "data") at += 8 + buf.getInt(at + 4)
        return ShortArray(buf.getInt(at + 4) / 2) { buf.getShort(at + 8 + it * 2) }
    }

    /** Steady noise at about [db] dBFS, [seconds] long. */
    private fun noise(db: Double, seconds: Int, rnd: Random): ShortArray {
        val sigma = 32768 * Math.pow(10.0, db / 20)
        return ShortArray(Wav.RATE * seconds) { (rnd.nextGaussian() * sigma).toInt().coerceIn(-32768, 32767).toShort() }
    }

    private fun events(audio: ShortArray): List<Endpointer.Event> {
        val e = Endpointer(frameMillis = RecordingEar.FRAME_MILLIS, pauseMillis = 2500)
        val n = VoiceDetector.WINDOW
        return (0 until audio.size / n).mapNotNull { i ->
            val f = audio.copyOfRange(i * n, i * n + n)
            e.push(f, vad.isSpeech(f))
        }
    }

    private fun mixed(bed: ShortArray, voice: ShortArray, at: Int): ShortArray {
        val out = bed.copyOf()
        for (i in voice.indices) out[at + i] = (out[at + i] + voice[i]).coerceIn(-32768, 32767).toShort()
        return out
    }

    private fun sentenceIsOneUtterance(roomDb: Double) {
        val v = voice()
        val bed = noise(roomDb, 1 + v.size / Wav.RATE + 5, Random(1))
        val ev = events(mixed(bed, v, Wav.RATE))
        assertTrue("$roomDb dB: $ev", ev.first() is Endpointer.Event.Started)
        val ended = ev.filterIsInstance<Endpointer.Event.Ended>()
        assertEquals("$roomDb dB: one sentence, ended: $ev", 1, ended.size)
        val pcm = ended[0].pcm
        assertTrue("$roomDb dB: ${pcm.size} of ${v.size}", pcm.size >= v.size - 4800 && pcm.size <= v.size + Wav.RATE * 3)
    }

    @Test fun aSentenceInAQuietRoomEnds() = sentenceIsOneUtterance(-60.0)

    @Test fun aSentenceInALoudRoomEnds() = sentenceIsOneUtterance(-30.0)

    @Test fun aLoudRoomAloneIsNotSpeech() {
        val ev = events(noise(-25.0, 5, Random(2)))
        assertTrue("$ev", ev.none { it is Endpointer.Event.Ended })
    }
}
