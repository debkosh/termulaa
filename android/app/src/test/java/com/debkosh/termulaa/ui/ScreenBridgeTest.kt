package com.debkosh.termulaa.ui

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import androidx.test.core.app.ApplicationProvider
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner

@RunWith(RobolectricTestRunner::class)
class ScreenBridgeTest {

    /** A phone whose person gives a finger, or not. */
    private class Accounts(override val able: Boolean = true) : MacAccounts {
        val kept = HashMap<String, MacAccount>()
        var finger = true
        override fun has(machineId: String) = machineId in kept
        override fun keep(machineId: String, label: String, account: MacAccount) { if (finger) kept[machineId] = account }
        override fun read(machineId: String, label: String, got: (MacAccount?) -> Unit) = got(kept[machineId].takeIf { finger })
        override fun forget(machineId: String) { kept.remove(machineId) }
    }

    private val context = ApplicationProvider.getApplicationContext<Context>()
    private val accounts = Accounts()
    private var closed = 0
    private val page = ScreenBridge(context, "aa", "studio", accounts) { closed++ }

    private fun ask(message: String, of: ScreenBridge = page): JSONObject? {
        var said: String? = null
        of.hear(message) { said = it }
        return said?.let(::JSONObject)
    }

    @Test
    fun `a password is kept for its own machine, and given only for a finger`() {
        assertFalse(ask("""{"t":"app"}""")!!.getBoolean("saved"))
        ask("""{"t":"save","name":"me","password":"right"}""")
        assertTrue(ask("""{"t":"app"}""")!!.getBoolean("saved"))
        assertFalse(ask("""{"t":"app"}""", ScreenBridge(context, "bb", "other", accounts) {})!!.getBoolean("saved"))
        assertEquals("right", ask("""{"t":"password"}""")!!.getString("password"))
        accounts.finger = false
        assertFalse(ask("""{"t":"password"}""")!!.has("password"))
        ask("""{"t":"forget"}""")
        assertFalse(ask("""{"t":"app"}""")!!.getBoolean("saved"))
    }

    @Test
    fun `the clipboard goes both ways, and the page can close`() {
        val clipboard = context.getSystemService(ClipboardManager::class.java)
        clipboard.setPrimaryClip(ClipData.newPlainText("", "from the phone"))
        assertEquals("from the phone", ask("""{"t":"clip"}""")!!.getString("text"))
        ask("""{"t":"copy","text":"from the Mac"}""")
        assertEquals("from the Mac", clipboard.primaryClip!!.getItemAt(0).text)
        ask("""{"t":"close"}""")
        assertEquals(1, closed)
    }

    @Test
    fun `a phone that cannot keep a password says so`() {
        assertFalse(ask("""{"t":"app"}""", ScreenBridge(context, "aa", "studio", Accounts(able = false)) {})!!.getBoolean("saves"))
    }
}
