package com.debkosh.termulaa.speech

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class EndpointerTest {
    private fun frame(mark: Int) = ShortArray(480) { mark.toShort() }

    /** Feeds speech (true) and silence (false) frames; each frame's samples carry its index. */
    private fun run(e: Endpointer, pattern: List<Boolean>): List<Endpointer.Event> {
        val out = ArrayList<Endpointer.Event>()
        pattern.forEachIndexed { i, s -> e.push(frame(i), s)?.let { out += it } }
        return out
    }

    private fun frames(pcm: ShortArray) = (pcm.indices step 480).map { pcm[it].toInt() }

    @Test
    fun `a sentence starts with a little audio before it and ends after the pause, keeping a short tail`() {
        val e = Endpointer(frameMillis = 30, pauseMillis = 300, preRollMillis = 90, minSpeechMillis = 90, tailMillis = 60)
        // 5 silent, 10 speech, 2 silent (a breath), 5 speech, then silence.
        val pattern = List(5) { false } + List(10) { true } + List(2) { false } + List(5) { true } + List(20) { false }
        val events = run(e, pattern)
        assertEquals(2, events.size)
        assertTrue(events[0] === Endpointer.Event.Started)
        val ended = events[1] as Endpointer.Event.Ended
        // Frames 2..4 before it (90 ms), the speech and the breath, and 2 tail frames.
        assertEquals((2..23).toList(), frames(ended.pcm))
    }

    @Test
    fun `the pause has to last the whole setting`() {
        val e = Endpointer(frameMillis = 30, pauseMillis = 300)
        val events = run(e, List(20) { true } + List(9) { false } + List(20) { true })
        assertEquals(listOf(Endpointer.Event.Started), events)
    }

    @Test
    fun `a click is dropped, not sent`() {
        val e = Endpointer(frameMillis = 30, pauseMillis = 300, minSpeechMillis = 250)
        val events = run(e, List(3) { false } + List(2) { true } + List(15) { false })
        assertEquals(listOf(Endpointer.Event.Started, Endpointer.Event.Dropped), events)
    }

    @Test
    fun `a long sentence is cut at the cap`() {
        val e = Endpointer(frameMillis = 30, pauseMillis = 300, maxMillis = 900)
        val events = run(e, List(40) { true })
        assertTrue(events[1] is Endpointer.Event.Ended)
        assertEquals(30, (events[1] as Endpointer.Event.Ended).pcm.size / 480)
    }

    @Test
    fun `flush hands over what was said when the phone is about to speak`() {
        val e = Endpointer(frameMillis = 30, pauseMillis = 3000)
        run(e, List(20) { true })
        assertTrue(e.flush() is Endpointer.Event.Ended)
        assertNull(e.flush())
    }
}
