package com.debkosh.termulaa.speech

import android.util.Log
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.debkosh.termulaa.AppGraph
import com.debkosh.termulaa.ui.CallsTab
import com.debkosh.termulaa.ui.TermulaaTheme
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.coroutines.flow.first
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.nio.ByteBuffer
import java.nio.ByteOrder

/**
 * On a device or emulator with internet: Whisper on the phone end to end.
 * Downloads the model (about 160 MB) if it is not there, transcribes a
 * recorded sentence (macOS "Rishi", en-IN) with sherpa-onnx, and saves a
 * screenshot of the Calls tab's Recognition card to /sdcard/Download.
 */
@RunWith(AndroidJUnit4::class)
class PhoneWhisperDeviceTest {
    @get:Rule val rule = createComposeRule()

    private val inst = InstrumentationRegistry.getInstrumentation()
    private val graph = AppGraph.get(inst.targetContext)

    @Test
    fun transcribesASentenceOnThePhone() = runBlocking {
        val whisper = graph.ears.phoneWhisper
        whisper.fetch()
        withTimeout(15 * 60_000L) { whisper.state.first { it == PhoneWhisper.State.Ready || it is PhoneWhisper.State.Failed } }
        assertTrue("model: ${whisper.state.value}", whisper.ready)

        val pcm = readWav(inst.context.assets.open("rishi-sample.wav").use { it.readBytes() })
        val start = System.currentTimeMillis()
        val first = whisper.transcribe(pcm).getOrThrow()
        val loadAndRun = System.currentTimeMillis() - start
        val again = System.currentTimeMillis()
        whisper.transcribe(pcm).getOrThrow()
        val run = System.currentTimeMillis() - again
        Log.i("PhoneWhisperTest", "heard in ${loadAndRun} ms (with load), ${run} ms warm: $first")
        val lower = first.lowercase()
        assertTrue(first, "session" in lower && "orchestrator" in lower)
    }

    @Test
    fun recognitionCard() {
        graph.pushStore.recognition = Recognition.WHISPER_PHONE
        rule.setContent { TermulaaTheme { CallsTab(System.currentTimeMillis()) {} } }
        rule.onNodeWithTag("recognition-WHISPER_PHONE").performClick()
        rule.waitForIdle()
        Thread.sleep(800)
        capture("recognition-whisper-phone")
        // An emulator without audio hears silence: the test must end by itself and say so.
        rule.onNodeWithTag("recognition-test").performClick()
        Thread.sleep(22_000)
        rule.waitForIdle()
        capture("recognition-test")
        rule.onNodeWithTag("recognition-GOOGLE_CLOUD").performClick()
        rule.waitForIdle()
        Thread.sleep(800)
        capture("recognition-google")
        graph.pushStore.recognition = Recognition.ANDROID_ONLINE
    }

    private fun capture(name: String) {
        val pfd = inst.uiAutomation.executeShellCommand("screencap -p /sdcard/Download/tour-$name.png")
        android.os.ParcelFileDescriptor.AutoCloseInputStream(pfd).use { it.readBytes() }
    }

    /** The samples of a 16-bit mono WAV's data chunk, past any other chunks. */
    private fun readWav(b: ByteArray): ShortArray {
        val buf = ByteBuffer.wrap(b).order(ByteOrder.LITTLE_ENDIAN)
        var at = 12
        while (at + 8 <= b.size) {
            val id = String(b, at, 4)
            val size = buf.getInt(at + 4)
            if (id == "data") {
                val n = minOf(size, b.size - at - 8) / 2
                return ShortArray(n) { buf.getShort(at + 8 + it * 2) }
            }
            at += 8 + size
        }
        error("no data chunk")
    }
}
