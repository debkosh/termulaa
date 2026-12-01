package com.debkosh.termulaa.call

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ByeTest {
    @Test fun byeEndsTheCall() {
        for (s in listOf("bye", "okay bye-bye", "Okay, bye-bye!", "Goodbye.", "ok bye for now", "Hang up",
            "that's all", "thanks, bye", "bye then")) {
            assertTrue(s, Calls.isBye(s))
        }
    }

    @Test fun sentencesWithByeDoNot() {
        for (s in listOf("say bye to the release", "bye means the build is done", "okay", "goodbye world test")) {
            assertFalse(s, Calls.isBye(s))
        }
    }
}
