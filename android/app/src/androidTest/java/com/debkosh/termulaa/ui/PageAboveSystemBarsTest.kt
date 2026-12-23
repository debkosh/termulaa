package com.debkosh.termulaa.ui

import android.os.ParcelFileDescriptor
import android.view.View
import android.view.ViewGroup
import android.webkit.WebView
import androidx.activity.ComponentActivity
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.filters.SdkSuppress
import androidx.test.platform.app.InstrumentationRegistry
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

/**
 * Android 15 and later draw the app under the navigation buttons; before that the
 * system kept it clear of them, so an older emulator cannot show this failing.
 */
@RunWith(AndroidJUnit4::class)
@SdkSuppress(minSdkVersion = 35)
class PageAboveSystemBarsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val inst = InstrumentationRegistry.getInstrumentation()
    private val server = MockWebServer()

    @Before fun open() {
        val html = """<meta name=viewport content="width=device-width"><body style="margin:0;height:100vh;display:flex;
            flex-direction:column;background:#234"><textarea style="flex:1"></textarea>
            <button style="height:48px">Take control</button>"""
        repeat(3) { server.enqueue(MockResponse().setHeader("Content-Type", "text/html").setBody(html)) }
        server.start(java.net.InetAddress.getByName("127.0.0.1"), 0)
        val url = server.url("/browser").toString()
        rule.setContent { TermulaaTheme { TerminalScreen("asha-laptop", url, onBack = {}, onAuthFailed = { false }) } }
        rule.waitUntil(20_000) { rule.runOnUiThread { page()?.progress == 100 && page()!!.height > 0 } }
    }

    @After fun close() = server.shutdown()

    @Test fun endsAboveTheNavigationBar() {
        shot("page-navigation-bar")
        val (bottom, clear) = edges(WindowInsetsCompat.Type.navigationBars())
        assertEquals(clear, bottom)
    }

    @Test fun endsAboveTheKeyboard() {
        val at = rule.runOnUiThread { IntArray(2).also { page()!!.getLocationOnScreen(it) } }
        shell("input tap ${at[0] + 300} ${at[1] + 300}")
        rule.waitUntil(20_000) { edges(WindowInsetsCompat.Type.ime()).let { it.second < window().height && it.first == it.second } }
        shot("page-keyboard")
    }

    private fun window(): View = rule.activity.window.decorView

    /** Where the page ends, and where the bars of [type] begin. */
    private fun edges(type: Int): Pair<Int, Int> = rule.runOnUiThread {
        val inset = ViewCompat.getRootWindowInsets(window())!!.getInsets(type).bottom
        if (type == WindowInsetsCompat.Type.navigationBars()) assertTrue("no navigation bar here", inset > 0)
        val at = IntArray(2).also { page()!!.getLocationInWindow(it) }
        at[1] + page()!!.height to window().height - inset
    }

    private fun page(): WebView? = find(window())

    private fun find(v: View): WebView? = when (v) {
        is WebView -> v
        is ViewGroup -> (0 until v.childCount).firstNotNullOfOrNull { find(v.getChildAt(it)) }
        else -> null
    }

    private fun shell(command: String) {
        ParcelFileDescriptor.AutoCloseInputStream(inst.uiAutomation.executeShellCommand(command)).use { it.readBytes() }
    }

    private fun shot(name: String) {
        Thread.sleep(800)
        shell("screencap -p /sdcard/Download/$name.png")
    }
}
