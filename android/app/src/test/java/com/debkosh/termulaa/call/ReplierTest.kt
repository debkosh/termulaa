package com.debkosh.termulaa.call

import com.debkosh.termulaa.net.InMemorySecretStore
import com.debkosh.termulaa.net.MemdClient
import com.debkosh.termulaa.net.MemdCookieJar
import com.debkosh.termulaa.push.Address
import kotlinx.coroutines.delay
import kotlinx.coroutines.joinAll
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

/** Who is told, and how: the machine when it lists the agent, its terminal when its termulaa is older. */
class ReplierTest {
    private val server = MockWebServer()
    private val answers = HashMap<String, MockResponse>()
    private val posted = mutableListOf<String>()
    private lateinit var replier: Replier

    @Before fun setUp() {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                if (request.method == "POST") posted += "${request.path} ${request.body.readUtf8()}"
                return answers[request.path] ?: MockResponse().setResponseCode(404)
            }
        }
        server.start()
        val secrets = InMemorySecretStore()
        replier = Replier(MemdClient({ server.url("/").toString().trimEnd('/') }, secrets, MemdCookieJar(secrets) { _, _ -> }))
        json("/rc/api/agents", """{"agents":[{"id":"m1","label":"laptop","url":"/m1/"}]}""")
    }

    @After fun tearDown() { server.shutdown() }

    private fun json(path: String, body: String) {
        answers[path] = MockResponse().setHeader("Content-Type", "application/json").setBody(body)
    }

    private fun send(to: Address) = runBlocking { replier.send(to) { "[phone] yes" } }

    @Test fun anAgentWithoutATerminalIsToldThroughItsMachine() {
        answers["/m1/api/agents/s1/reply"] = MockResponse().setResponseCode(204)
        assertEquals(Sent(), send(Address("laptop", "s1", "")))
        assertEquals(listOf("""/m1/api/agents/s1/reply {"text":"[phone] yes"}"""), posted)
    }

    @Test fun whatComesAfterTheAnswerIsKept() {
        answers["/m1/api/agents/s1/reply"] = MockResponse().setResponseCode(202)
        assertEquals(Sent(later = true), send(Address("laptop", "s1", "")))
    }

    @Test fun anOlderTermulaaTypesItWhereItIsTold() {
        answers["/m1/api/type"] = MockResponse().setResponseCode(204)
        assertEquals(Sent(), send(Address("laptop", "s1", "%3")))
        assertEquals("""/m1/api/type {"pane":"%3","text":"[phone] yes"}""", posted.last())
    }

    @Test fun aMachineThatCannotReachItSaysWhy() {
        answers["/m1/api/agents/s1/reply"] = MockResponse().setResponseCode(409).setBody("it can only be answered on its own screen now\n")
        assertEquals(Sent("it can only be answered on its own screen now"), send(Address("laptop", "s1", "%3")))
        assertTrue(posted.none { it.startsWith("/m1/api/type") })
    }

    @Test fun nothingIsTypedForAnAgentThatEnded() {
        json("/m1/api/agents", """{"agents":[]}""")
        assertEquals(Sent("it has ended"), send(Address("laptop", "s1", "%3")))
        assertTrue(posted.none { it.startsWith("/m1/api/type") })
    }

    @Test fun whatIsSaidArrivesInTheOrderItWasSaid() = runBlocking {
        answers["/m1/api/agents/s1/reply"] = MockResponse().setResponseCode(204)
        val to = Address("laptop", "s1", "")
        listOf(
            launch { replier.send(to) { delay(200); "[call] opening" } }, // looks up his name first
            launch { replier.send(to) { "[voice] one" } },
            launch { replier.send(to) { "[voice] two" } },
        ).joinAll()
        assertEquals(listOf("[call] opening", "[voice] one", "[voice] two"),
            posted.map { it.substringAfter("\"text\":\"").removeSuffix("\"}") })
    }

    @Test fun aMachineThatIsOffIsNamed() {
        assertEquals(Sent("desktop is not connected"), send(Address("desktop", "s1", "%3")))
    }

    @Test fun itsMachineSaysWhetherItCanBeAnswered() = runBlocking {
        json("/m1/api/agents/s1", """{"id":"s1","can_reply":true}""")
        json("/m1/api/agents/s2", """{"id":"s2","can_reply":false}""")
        assertTrue(replier.canAnswer(Address("laptop", "s1", "")))
        assertFalse(replier.canAnswer(Address("laptop", "s2", "")))
        assertFalse(replier.canAnswer(Address("desktop", "s1", "")))
    }
}
