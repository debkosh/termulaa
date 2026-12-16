package com.debkosh.termulaa.call

import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.debkosh.termulaa.AppGraph
import com.debkosh.termulaa.data.Reply
import com.debkosh.termulaa.push.HistoryEntry
import com.debkosh.termulaa.push.PushMessage
import com.debkosh.termulaa.push.PushStore
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith

/** A session call through Android's real call system: rings, is answered, hangs up, is logged. */
@RunWith(AndroidJUnit4::class)
class CallFlowTest {
    private val inst = InstrumentationRegistry.getInstrumentation()
    private val context = inst.targetContext
    private val graph = AppGraph.get(context)
    private val m = PushMessage(level = "decision", from = "[project-b] testing",
        title = "Should I hold the testing window for two hours?", machine = "nowhere", pane = "%1")

    @Before fun setUp() {
        inst.uiAutomation.executeShellCommand("pm grant ${context.packageName} android.permission.RECORD_AUDIO").close()
        Thread.sleep(300)
        graph.pushHistory.clear(m.from!!)
        graph.pushStore.availability = PushStore.Availability.RING
        graph.pushStore.callAlways = true
    }

    @After fun tearDown() {
        inst.runOnMainSync { graph.calls.hangUp() }
        graph.pushStore.availability = PushStore.Availability.OFF
        graph.pushStore.callAlways = false
    }

    /** A machine, "laptop", with one agent; what is posted to it, in order. The first reply is given, later ones are kept. */
    private fun withLaptop(reply: String, canReply: Boolean = true, test: (posted: List<String>) -> Unit) {
        val posted = java.util.Collections.synchronizedList(mutableListOf<String>())
        val server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                fun json(body: String) = MockResponse().setHeader("Content-Type", "application/json").setBody(body)
                return when (request.path) {
                    "/rc/api/agents" -> json("""{"agents":[{"id":"m1","label":"laptop","url":"/m1/"}]}""")
                    "/api/session" -> json("""{"user":{"username":"asha"}}""")
                    "/m1/api/agents/s1" -> json("""{"id":"s1","reply":"$reply","can_reply":$canReply}""")
                    "/m1/api/agents/s1/reply" -> {
                        posted += JSONObject(request.body.readUtf8()).getString("text")
                        MockResponse().setResponseCode(if (posted.size == 1) 204 else 202)
                    }
                    else -> MockResponse().setResponseCode(404)
                }
            }
        }
        server.start()
        val before = graph.currentBase()
        graph.setBase(server.url("/").toString().trimEnd('/'))
        try {
            test(posted)
        } finally {
            inst.runOnMainSync { graph.calls.hangUp() }
            graph.setBase(before)
            server.shutdown()
        }
    }

    private fun say(vararg sentences: String) = inst.runOnMainSync { sentences.forEach(graph.calls::heard) }

    private fun pickUp(m: PushMessage) {
        assertTrue(graph.calls.offer(m, fresh = true))
        waitFor("ringing") { graph.calls.state.value?.ringing == true }
        inst.runOnMainSync { graph.calls.answer() }
    }

    @Test fun oneThatWaitsIsToldOnlyWhatHeSays() = withLaptop(Reply.WAIT) { posted ->
        pickUp(m.copy(machine = "laptop", key = "s1", pane = null, reply = Reply.WAIT))
        say("Tea, please.", "And a biscuit.")
        waitFor("both sentences") { posted.size == 2 && graph.calls.state.value?.doing == "Kept" }
        // The next question is said in the same call.
        assertTrue(graph.calls.offer(m.copy(title = "Which biscuit?", machine = "laptop", key = "s1", pane = null, reply = Reply.WAIT), fresh = true))
        waitFor("the next question") { graph.calls.state.value?.lines?.last()?.text?.contains("Which biscuit") == true }
        inst.runOnMainSync { graph.calls.hangUp() }
        Thread.sleep(1500)
        assertEquals(listOf("[voice] Tea, please.", "[voice] And a biscuit."), posted)
    }

    @Test fun oneInATerminalIsToldOfTheCall() = withLaptop(Reply.TERMINAL) { posted ->
        pickUp(m.copy(machine = "laptop", key = "s1", pane = "%1", reply = Reply.TERMINAL))
        say("Go on.")
        waitFor("the opening and the sentence") { posted.size == 2 }
        inst.runOnMainSync { graph.calls.hangUp() }
        waitFor("the closing") { posted.size == 3 }
        assertEquals(listOf("[call]", "[voice]", "[call ended]"), posted.map { it.substringBefore("]") + "]" })
    }

    @Test fun oneThatStoppedWaitingDoesNotRing() = withLaptop(Reply.WAIT, canReply = false) {
        assertFalse(graph.calls.offer(m.copy(machine = "laptop", key = "s1", pane = "%1", reply = Reply.WAIT), fresh = true))
    }

    private fun calls() = graph.pushHistory.entries.value.filter { it.from == m.from && it.kind == HistoryEntry.CALL }

    private fun waitFor(what: String, ok: () -> Boolean) {
        val end = System.currentTimeMillis() + 10_000
        while (!ok()) {
            if (System.currentTimeMillis() > end) throw AssertionError("timed out waiting for $what")
            Thread.sleep(100)
        }
    }

    @Test fun ringsAnswersAndHangsUp() {
        assertTrue("a decision should ring", graph.calls.wants(m))
        assertTrue(graph.calls.offer(m, fresh = true))
        waitFor("ringing") { graph.calls.state.value?.ringing == true }
        inst.runOnMainSync { graph.calls.answer() }
        waitFor("connected") { graph.calls.state.value?.let { !it.ringing } == true }
        val s = graph.calls.state.value!!
        assertTrue("the message is said", s.lines.first().text.contains("testing window"))

        // A later message from the same session is said in the call, not notified.
        assertTrue(graph.calls.offer(m.copy(title = "Asking ux now."), fresh = true))
        waitFor("said in the call") { graph.calls.state.value?.lines?.any { it.text.contains("Asking ux") } == true }
        // Another session's message stays a notification.
        assertFalse(graph.calls.offer(m.copy(from = "[project-b] release", pane = "%2"), fresh = true))

        inst.runOnMainSync { graph.calls.hangUp() }
        waitFor("ended") { graph.calls.state.value == null }
        val log = calls()
        assertEquals(1, log.size)
        assertTrue(log[0].title.startsWith("Incoming call"))
    }

    @Test fun declinedIsAMissedCallAndANotification() {
        assertTrue(graph.calls.offer(m, fresh = true))
        waitFor("ringing") { graph.calls.state.value?.ringing == true }
        inst.runOnMainSync { graph.calls.decline() }
        waitFor("ended") { graph.calls.state.value == null }
        assertEquals("Declined call", calls().single().title)
    }

    @Test fun notAvailableStaysANotification() {
        graph.pushStore.availability = PushStore.Availability.OFF
        assertFalse(graph.calls.offer(m, fresh = true))
        assertNull(graph.calls.state.value)
        // Nowhere to answer it, so it never rings: no machine, or no terminal and none that says it can.
        graph.pushStore.availability = PushStore.Availability.RING
        assertFalse(graph.calls.offer(m.copy(machine = null), fresh = true))
        assertFalse(graph.calls.offer(m.copy(pane = null), fresh = true))
    }

    /** With a recording engine, the app's own microphone is open, and not silenced, once the message is said. */
    @Test fun recordingEngineListensInACall() {
        val was = graph.pushStore.recognition
        graph.pushStore.recognition = com.debkosh.termulaa.speech.Recognition.WHISPER_MAC
        try {
            assertTrue(graph.calls.offer(m, fresh = true))
            waitFor("ringing") { graph.calls.state.value?.ringing == true }
            inst.runOnMainSync { graph.calls.answer() }
            val audio = context.getSystemService(android.media.AudioManager::class.java)
            val end = System.currentTimeMillis() + 30_000
            var mine: android.media.AudioRecordingConfiguration? = null
            while (mine == null && System.currentTimeMillis() < end) {
                mine = audio.activeRecordingConfigurations.firstOrNull {
                    it.clientAudioSource == android.media.MediaRecorder.AudioSource.VOICE_COMMUNICATION
                }
                if (mine == null) Thread.sleep(200)
            }
            assertNotNull("the call's microphone never opened", mine)
            assertFalse("the call's microphone is silenced", mine!!.isClientSilenced)
        } finally {
            graph.pushStore.recognition = was
        }
    }

    @Test fun callingASession() {
        var err: String? = "unset"
        inst.runOnMainSync { err = graph.calls.call(m.from!!, m.answerTo!!) }
        assertNull(err)
        waitFor("connected") { graph.calls.state.value?.let { !it.ringing } == true }
        assertNotNull(graph.calls.state.value)
        inst.runOnMainSync { graph.calls.hangUp() }
        waitFor("ended") { graph.calls.state.value == null }
        assertTrue(calls().single().title.startsWith("Outgoing call"))
    }
}
