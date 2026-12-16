package com.debkosh.termulaa.data

import androidx.test.core.app.ApplicationProvider
import com.debkosh.termulaa.store.AppStore
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner

@RunWith(RobolectricTestRunner::class)
class AppStoreTest {
    @Test fun signingOutForgetsTheServerButNotTheUsedPairingLink() = runBlocking {
        val store = AppStore(ApplicationProvider.getApplicationContext())
        store.setServerUrl("https://x.example")
        store.setUsedPairLink("termulaa://pair?server=x&code=1")
        store.clearAll()
        assertNull(store.serverUrlNow())
        assertEquals("termulaa://pair?server=x&code=1", store.usedPairLinkNow())
    }

    @Test fun storingSomethingElseSaysNothingAboutTheServer() = runBlocking {
        val store = AppStore(ApplicationProvider.getApplicationContext())
        val told = mutableListOf<String?>()
        val watch = launch(Dispatchers.Unconfined) { store.serverUrl.collect { told += it } }
        store.setUsedPairLink("termulaa://pair?server=x&code=1")
        store.setServerUrl("https://x.example")
        withTimeout(5_000) { while ("https://x.example" !in told) delay(10) }
        watch.cancel()
        assertEquals(listOf(null, "https://x.example"), told)
    }
}
