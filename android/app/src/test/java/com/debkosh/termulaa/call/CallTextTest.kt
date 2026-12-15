package com.debkosh.termulaa.call

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class CallTextTest {
    @Test
    fun `a call says who it is and carries its own rules`() {
        for (line in listOf(CallText.answered("Ada"), CallText.calling("Ada"))) {
            assertTrue(line, line.startsWith("[call] Ada "))
            assertTrue(line, "termulaa notify info" in line && "[voice]" in line && "[call ended]" in line)
            // The agent takes one line of at most 4000 bytes.
            assertTrue(line, '\n' !in line && line.length < 4000)
        }
        assertTrue(CallText.ended("Ada").startsWith("[call ended] Ada "))
        assertFalse(Regex("\\b(he|him|his|she|her)\\b").containsMatchIn(CallText.calling("Ada") + CallText.ended("Ada")))
    }
}
