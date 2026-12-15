package com.debkosh.termulaa.push

import com.debkosh.termulaa.net.InMemorySecretStore
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class OwnServerTest {
    @Test
    fun `the server's channel goes with the pairing, the key stays`() {
        val store = PushStore(InMemorySecretStore())
        val key = store.makeKeys()
        assertFalse(store.isSetUp)
        store.useOwnServer("https://t.example/notify/one")
        store.enabled = true
        assertTrue(store.isSetUp && store.onOwnServer)
        store.leaveServer()
        assertFalse(store.isSetUp || store.onOwnServer || store.enabled)
        assertEquals(key, store.makeKeys())
    }

    @Test
    fun `a phone set up by hand keeps its address until told otherwise`() {
        val store = PushStore(InMemorySecretStore())
        store.setUp()
        assertFalse(store.onOwnServer)
        store.lastId = "abc"
        store.useOwnServer("https://t.example/notify/one")
        assertNull(store.lastId)
        store.lastId = "def"
        store.useOwnServer("https://t.example/notify/one")
        assertEquals("def", store.lastId)
        store.useAddress("https://ntfy.sh/abcdefghijklmnopqrstuv")
        assertFalse(store.onOwnServer)
    }

    @Test
    fun `only a message that says where it runs can be answered`() {
        assertNull(PushMessage(machine = "mac").answerTo)
        assertNull(PushMessage(machine = "mac", pane = "").answerTo)
        assertEquals(Address("mac", "abc123"), PushMessage(machine = "mac", pane = "abc123").answerTo)
    }
}
