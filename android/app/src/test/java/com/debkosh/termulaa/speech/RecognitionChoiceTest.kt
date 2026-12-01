package com.debkosh.termulaa.speech

import com.debkosh.termulaa.net.InMemorySecretStore
import com.debkosh.termulaa.push.PushStore
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class RecognitionChoiceTest {
    @Test
    fun `an engine that is not ready falls back to Android online and says so`() {
        assertEquals(Recognition.WHISPER_PHONE to null, Recognition.usable(Recognition.WHISPER_PHONE, whisperOnPhone = true, googleKey = false))
        val (r, note) = Recognition.usable(Recognition.WHISPER_PHONE, whisperOnPhone = false, googleKey = true)
        assertEquals(Recognition.ANDROID_ONLINE, r)
        assertEquals(true, note!!.startsWith("Whisper is not on the phone yet"))
        assertEquals(Recognition.ANDROID_ONLINE, Recognition.usable(Recognition.GOOGLE_CLOUD, true, googleKey = false).first)
        assertEquals(Recognition.WHISPER_MAC to null, Recognition.usable(Recognition.WHISPER_MAC, false, false))
    }

    @Test
    fun `the old online switch carries over, and the key and words are kept`() {
        val secrets = InMemorySecretStore()
        val store = PushStore(secrets)
        assertEquals(Recognition.ANDROID_ONLINE, store.recognition)
        secrets.put("call_online_speech", "0")
        assertEquals(Recognition.ANDROID_DEVICE, store.recognition)
        store.recognition = Recognition.GOOGLE_CLOUD
        assertEquals(Recognition.GOOGLE_CLOUD, store.recognition)

        store.googleSpeechKey = "  "
        assertNull(store.googleSpeechKey)
        store.googleSpeechKey = " AIza-x "
        assertEquals("AIza-x", store.googleSpeechKey)

        assertEquals(Vocabulary.DEFAULT, store.vocabulary)
        store.vocabulary = Vocabulary.parse("memd, termulaa\n\n kal subah \nmemd")
        assertEquals(listOf("memd", "termulaa", "kal subah"), store.vocabulary)
    }
}
