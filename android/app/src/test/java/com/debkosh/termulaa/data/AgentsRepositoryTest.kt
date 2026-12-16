package com.debkosh.termulaa.data

import com.debkosh.termulaa.net.InMemorySecretStore
import com.debkosh.termulaa.net.MemdClient
import com.debkosh.termulaa.net.MemdCookieJar
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import java.io.File

class AgentsRepositoryTest {
    private val server = MockWebServer()
    private val file = File.createTempFile("agents", ".json").also { it.delete() }
    private val answers = HashMap<String, MockResponse>()
    private lateinit var client: MemdClient

    private val laptop = Machine("m1", "laptop", url = "/rc/t/m1/")
    private val linux = Machine("m2", "linux", url = "/rc/t/m2/")

    @Before fun setUp() {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse =
                answers[request.path] ?: MockResponse().setResponseCode(404)
        }
        server.start()
        val secrets = InMemorySecretStore()
        client = MemdClient({ server.url("/").toString().trimEnd('/') }, secrets, MemdCookieJar(secrets) { _, _ -> })
        say("/rc/t/m1/api/agents", """{"agents":[{"id":"s1","name":"checkout","state":"needs","at":5,"can_reply":true,
            "ask":{"id":"q1","title":"Run it?","detail":"make"}}]}""")
        say("/rc/t/m2/api/agents", """{"agents":[{"id":"s2","name":"search","state":"working","at":6}]}""")
    }

    @After fun tearDown() { server.shutdown() }

    private fun say(path: String, body: String) {
        answers[path] = MockResponse().setHeader("Content-Type", "application/json").setBody(body)
    }

    private fun AgentsRepository.named(id: String) = machines.value.firstOrNull { it.id == id }

    @Test fun aMachineThatGoesOffKeepsItsAgentsAcrossARestart() = runBlocking {
        val repo = AgentsRepository(client, file)
        repo.refresh(listOf(laptop, linux))
        assertEquals(setOf("m1", "m2"), repo.machines.value.map { it.id }.toSet())

        repo.refresh(listOf(linux))
        assertNull(repo.named("m1")!!.url)
        assertEquals("checkout", repo.named("m1")!!.agents.single().name)
        assertNotNull(repo.named("m2")!!.url)

        val again = AgentsRepository(client, file)
        assertEquals("Run it?", again.named("m1")!!.agents.single().ask!!.title)
        assertNull("not answerable until the server says it is connected", again.named("m2")!!.url)
    }

    @Test fun anOlderTermulaaHasNoListAndAnEmptyOneIsAList() = runBlocking {
        answers.remove("/rc/t/m1/api/agents")
        say("/rc/t/m2/api/agents", """{"agents":[]}""")
        val repo = AgentsRepository(client, file)
        repo.refresh(listOf(laptop, linux))
        assertNull(repo.named("m1"))
        assertTrue(repo.named("m2")!!.agents.isEmpty())
    }

    @Test fun aMachinePairedAgainReplacesItself() = runBlocking {
        val repo = AgentsRepository(client, file)
        repo.refresh(listOf(laptop))
        say("/rc/t/m3/api/agents", """{"agents":[{"id":"s1","name":"checkout"}]}""")
        repo.refresh(listOf(Machine("m3", "laptop", url = "/rc/t/m3/")))
        assertEquals(listOf("m3"), repo.machines.value.map { it.id })
    }

    @Test fun messagesReadStayWhenTheListIsReadAgain() = runBlocking {
        val repo = AgentsRepository(client, file)
        repo.refresh(listOf(laptop))
        say("/rc/t/m1/api/agents/s1", """{"id":"s1","name":"checkout","messages":[{"id":"1","at":4,"who":"you","title":"Go"}]}""")
        repo.open("m1", "s1")
        repo.refresh(listOf(laptop))
        assertTrue(repo.named("m1")!!.agents.single().messages.single().mine)
    }

    @Test fun answeringSaysWhichAskAndWhenItIsOver() = runBlocking {
        val repo = AgentsRepository(client, file)
        repo.refresh(listOf(laptop))
        val row = agentRows(repo.machines.value, emptyList()).single()
        server.takeRequest()

        answers["/rc/t/m1/api/agents/s1/answer"] = MockResponse().setResponseCode(409).setBody("that was answered already\n")
        assertEquals("That was answered already.", repo.answer(row, row.agent.ask!!, true))
        assertEquals("""{"ask":"q1","allow":true}""", server.takeRequest().body.readUtf8())

        answers.remove("/rc/t/m1/api/agents/s1/answer")
        assertEquals("This agent has ended.", repo.answer(row, row.agent.ask!!, true))

        answers["/rc/t/m1/api/agents/s1/answer"] = MockResponse().setResponseCode(204)
        assertNull(repo.answer(row, row.agent.ask!!, false))
        assertNull(repo.named("m1")!!.agents.single().ask)
    }

    @Test fun openTerminalGivesTheAgentsOwnTabOrSaysWhyNot() = runBlocking {
        val repo = AgentsRepository(client, file)
        repo.refresh(listOf(laptop))
        val row = agentRows(repo.machines.value, emptyList()).single()
        val opened = mutableListOf<String>()
        val path = "/rc/t/m1/api/agents/s1/terminal"

        say(path, """{"tab":"t7"}""")
        assertNull(repo.terminal(row) { opened += it })
        assertEquals(listOf("t7"), opened)

        answers[path] = MockResponse().setResponseCode(409).setBody("its terminal is closed\n")
        assertEquals("Its terminal is closed.", repo.terminal(row) { opened += it })

        // 404: the agent is gone, or its machine runs 0.17.0 and lists it still.
        answers.remove(path)
        assertEquals("This agent has ended.", repo.terminal(row) { opened += it })
        assertEquals(listOf("t7"), opened)
        say("/rc/t/m1/api/agents/s1", """{"id":"s1","name":"checkout"}""")
        assertNull(repo.terminal(row) { opened += it })
        assertEquals(listOf("t7", ""), opened)
    }
}
