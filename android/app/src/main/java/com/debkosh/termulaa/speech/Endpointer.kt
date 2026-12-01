package com.debkosh.termulaa.speech

import kotlin.math.log10
import kotlin.math.sqrt

/**
 * Speech or not, one frame at a time, by loudness over a tracked noise floor.
 * The call records with the voice-communication source, so the platform's
 * noise suppressor has already flattened steady noise.
 */
class EnergyVad(private val marginDb: Double = 10.0, private val minDb: Double = -55.0) {
    private var floor = -60.0

    fun isSpeech(frame: ShortArray): Boolean {
        val db = level(frame)
        val speech = db > floor + marginDb && db > minDb
        if (db < floor) floor = db
        else if (!speech) floor += (db - floor) * 0.05
        return speech
    }

    companion object {
        /** dBFS of a frame; -100 for silence. */
        fun level(frame: ShortArray): Double {
            if (frame.isEmpty()) return -100.0
            var sum = 0.0
            for (s in frame) sum += s.toDouble() * s
            val rms = sqrt(sum / frame.size) / 32768.0
            return if (rms <= 0.00001) -100.0 else 20 * log10(rms)
        }
    }
}

/**
 * Cuts the frames into utterances: one starts at the first speech frame (with
 * a little audio from before it), and ends after [pauseMillis] of no speech,
 * the call's pause setting. Too little speech (a cough, a click) is dropped.
 */
class Endpointer(
    private val frameMillis: Int,
    private val pauseMillis: Int,
    private val preRollMillis: Int = 300,
    private val minSpeechMillis: Int = 250,
    private val maxMillis: Int = 30_000,
    private val tailMillis: Int = 300,
) {
    sealed class Event {
        object Started : Event()
        class Ended(val pcm: ShortArray) : Event()
        object Dropped : Event()
    }

    private val before = ArrayDeque<ShortArray>()
    private val frames = ArrayList<ShortArray>()
    private var speechFrames = 0
    private var silentRun = 0
    private val inUtterance get() = frames.isNotEmpty()

    fun push(frame: ShortArray, speech: Boolean): Event? {
        if (!inUtterance) {
            if (!speech) {
                before.addLast(frame)
                while (before.size * frameMillis > preRollMillis) before.removeFirst()
                return null
            }
            frames.addAll(before)
            before.clear()
            frames.add(frame)
            speechFrames = 1
            silentRun = 0
            return Event.Started
        }
        frames.add(frame)
        if (speech) {
            speechFrames++
            silentRun = 0
        } else {
            silentRun++
        }
        return when {
            silentRun * frameMillis >= pauseMillis -> finish()
            frames.size * frameMillis >= maxMillis -> finish()
            else -> null
        }
    }

    /** Ends what is being said now, as if the pause had come (the phone is about to speak). */
    fun flush(): Event? = if (inUtterance) finish() else null

    private fun finish(): Event {
        val keep = frames.size - maxOf(0, silentRun - tailMillis / frameMillis)
        val enough = speechFrames * frameMillis >= minSpeechMillis
        val out = if (enough) Event.Ended(join(frames.subList(0, keep))) else Event.Dropped
        frames.clear()
        speechFrames = 0
        silentRun = 0
        return out
    }

    private fun join(fs: List<ShortArray>): ShortArray {
        val out = ShortArray(fs.sumOf { it.size })
        var at = 0
        for (f in fs) {
            f.copyInto(out, at)
            at += f.size
        }
        return out
    }
}
