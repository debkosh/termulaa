package com.debkosh.termulaa.ui

import android.app.Activity
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.hardware.biometrics.BiometricManager
import android.hardware.biometrics.BiometricManager.Authenticators.BIOMETRIC_STRONG
import android.hardware.biometrics.BiometricPrompt
import android.os.Build
import android.os.CancellationSignal
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import android.util.Log
import androidx.annotation.RequiresApi
import androidx.core.content.edit
import org.json.JSONObject
import java.security.GeneralSecurityException
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

data class MacAccount(val name: String, val password: String)

/** What a Mac's screen is opened with, kept for the next time (docs/screen.md). */
interface MacAccounts {
    /** Whether this phone can keep one at all. */
    val able: Boolean
    fun has(machineId: String): Boolean
    /** Asks for a fingerprint. Nothing is kept when none is given. */
    fun keep(machineId: String, label: String, account: MacAccount)
    /** Asks for a fingerprint; null when none is given. */
    fun read(machineId: String, label: String, got: (MacAccount?) -> Unit)
    fun forget(machineId: String)
}

/**
 * Encrypted with a key in Android's keystore that works only right after a
 * fingerprint, once for each, and is lost when another finger is enrolled.
 */
class FingerprintAccounts(private val activity: Activity) : MacAccounts {

    private val prefs = activity.getSharedPreferences(FILE, Context.MODE_PRIVATE)

    override val able: Boolean
        get() = Build.VERSION.SDK_INT >= 30 &&
            activity.getSystemService(BiometricManager::class.java)?.canAuthenticate(BIOMETRIC_STRONG) == BiometricManager.BIOMETRIC_SUCCESS

    override fun has(machineId: String) = able && prefs.contains(machineId)

    override fun forget(machineId: String) = prefs.edit { remove(machineId) }

    override fun keep(machineId: String, label: String, account: MacAccount) {
        if (Build.VERSION.SDK_INT < 30 || !able) return
        val cipher = cipher { it.init(Cipher.ENCRYPT_MODE, key()) } ?: return
        ask("Remember the password for $label", "Not now", cipher) { opened ->
            val plain = JSONObject().put("name", account.name).put("password", account.password).toString()
            val sealed = opened?.doFinal(plain.toByteArray()) ?: return@ask
            prefs.edit { putString(machineId, encode(opened.iv) + " " + encode(sealed)) }
        }
    }

    override fun read(machineId: String, label: String, got: (MacAccount?) -> Unit) {
        val parts = prefs.getString(machineId, null)?.split(' ')
        if (Build.VERSION.SDK_INT < 30 || parts?.size != 2) return got(null)
        val cipher = cipher { it.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, decode(parts[0]))) }
        if (cipher == null) { // the key is gone, and with it what it locked
            forget(machineId)
            return got(null)
        }
        ask("Open the screen of $label", "Type the password", cipher) { opened ->
            got(opened?.let {
                try {
                    JSONObject(String(it.doFinal(decode(parts[1])))).run { MacAccount(getString("name"), getString("password")) }
                } catch (e: GeneralSecurityException) {
                    forget(machineId)
                    null
                }
            })
        }
    }

    @RequiresApi(30)
    private fun cipher(init: (Cipher) -> Unit): Cipher? {
        repeat(2) {
            try {
                return Cipher.getInstance("AES/GCM/NoPadding").also(init)
            } catch (e: GeneralSecurityException) { // another finger was enrolled
                Log.w("MacScreen", "a new key is needed: ${e.javaClass.simpleName}")
                keystore().deleteEntry(KEY)
                prefs.edit { clear() }
            }
        }
        return null
    }

    private fun keystore() = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }

    @RequiresApi(30)
    private fun key(): SecretKey = keystore().getKey(KEY, null) as SecretKey?
        ?: KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore").run {
            init(
                KeyGenParameterSpec.Builder(KEY, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                    .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                    .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                    .setKeySize(256)
                    .setUserAuthenticationRequired(true)
                    .setUserAuthenticationParameters(0, KeyProperties.AUTH_BIOMETRIC_STRONG)
                    .build()
            )
            generateKey()
        }

    @RequiresApi(30)
    private fun ask(title: String, no: String, cipher: Cipher, done: (Cipher?) -> Unit) {
        val main = activity.mainExecutor
        BiometricPrompt.Builder(activity)
            .setTitle(title)
            .setAllowedAuthenticators(BIOMETRIC_STRONG)
            .setNegativeButton(no, main) { _, _ -> done(null) }
            .build()
            .authenticate(BiometricPrompt.CryptoObject(cipher), CancellationSignal(), main, object : BiometricPrompt.AuthenticationCallback() {
                override fun onAuthenticationSucceeded(result: BiometricPrompt.AuthenticationResult) = done(result.cryptoObject.cipher)
                override fun onAuthenticationError(code: Int, message: CharSequence?) = done(null)
            })
    }

    private fun encode(b: ByteArray) = Base64.encodeToString(b, Base64.NO_WRAP)
    private fun decode(s: String) = Base64.decode(s, Base64.NO_WRAP)

    companion object {
        private const val FILE = "mac_accounts"
        private const val KEY = "mac_accounts"

        /** Signing out of the server leaves nothing of its machines here. */
        fun forgetAll(context: Context) = context.deleteSharedPreferences(FILE)
    }
}

/** What the Screen page asks of the app, as `termulaaApp` (src/cmd/termulaa/ui/screen.js). */
class ScreenBridge(
    context: Context,
    private val machineId: String,
    private val label: String,
    private val accounts: MacAccounts,
    private val onClose: () -> Unit,
) {
    private val clipboard = context.getSystemService(ClipboardManager::class.java)
    private val app = context

    fun hear(message: String, reply: (String) -> Unit) {
        val m = JSONObject(message)
        val say = { type: String, fill: JSONObject.() -> Unit -> reply(JSONObject().put("t", type).apply(fill).toString()) }
        when (m.optString("t")) {
            "app" -> say("app") { put("name", label).put("saves", accounts.able).put("saved", accounts.has(machineId)) }
            "password" -> accounts.read(machineId, label) { account ->
                say("password") { account?.let { put("name", it.name).put("password", it.password) } }
            }
            "save" -> accounts.keep(machineId, label, MacAccount(m.getString("name"), m.getString("password")))
            "forget" -> accounts.forget(machineId)
            "clip" -> say("clip") { put("text", clipboard?.primaryClip?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.coerceToText(app)?.toString().orEmpty()) }
            "copy" -> clipboard?.setPrimaryClip(ClipData.newPlainText("Mac", m.getString("text")))
            "close" -> onClose()
        }
    }
}
