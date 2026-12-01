package com.debkosh.termulaa.call

import android.content.ComponentName
import android.content.Context
import android.net.Uri
import android.os.Bundle
import android.telecom.CallAudioState
import android.telecom.Connection
import android.telecom.ConnectionRequest
import android.telecom.ConnectionService
import android.telecom.DisconnectCause
import android.telecom.PhoneAccount
import android.telecom.PhoneAccountHandle
import android.telecom.TelecomManager
import com.debkosh.termulaa.AppGraph

/**
 * Session calls as real calls (a self-managed phone account): Android rings,
 * routes the audio to earphones, honours a real call in progress, and gives
 * the earphone button answer and hang up. What happens in the call is
 * [Calls]'s; this only connects Android's side to it.
 */
class CallConnectionService : ConnectionService() {

    override fun onCreateIncomingConnection(account: PhoneAccountHandle?, request: ConnectionRequest?): Connection {
        val calls = AppGraph.get(this).calls
        return SessionConnection(calls).also { c ->
            c.setRinging()
            calls.connected(c, outgoing = false)
        }
    }

    override fun onCreateOutgoingConnection(account: PhoneAccountHandle?, request: ConnectionRequest?): Connection {
        val calls = AppGraph.get(this).calls
        return SessionConnection(calls).also { c ->
            c.setDialing()
            calls.connected(c, outgoing = true)
        }
    }

    override fun onCreateIncomingConnectionFailed(account: PhoneAccountHandle?, request: ConnectionRequest?) {
        AppGraph.get(this).calls.failed()
    }

    override fun onCreateOutgoingConnectionFailed(account: PhoneAccountHandle?, request: ConnectionRequest?) {
        AppGraph.get(this).calls.failed()
    }

    class SessionConnection(private val calls: Calls) : Connection() {
        init {
            connectionProperties = PROPERTY_SELF_MANAGED
            connectionCapabilities = CAPABILITY_MUTE or CAPABILITY_SUPPORT_HOLD
            audioModeIsVoip = true
        }

        override fun onShowIncomingCallUi() = calls.showRinging()
        override fun onAnswer() = calls.answer()
        override fun onAnswer(videoState: Int) = calls.answer()
        override fun onReject() = calls.decline()
        override fun onDisconnect() = calls.hangUp()
        override fun onAbort() = calls.hangUp()
        @Deprecated("Deprecated in Java")
        override fun onCallAudioStateChanged(state: CallAudioState?) {
            calls.audioChanged(state)
        }

        fun end(cause: Int) {
            setDisconnected(DisconnectCause(cause))
            destroy()
        }
    }

    companion object {
        fun handle(context: Context) = PhoneAccountHandle(
            ComponentName(context, CallConnectionService::class.java), "sessions",
        )

        /** Registers the phone account; cheap, and Android keeps the newest. */
        fun register(context: Context) {
            val telecom = context.getSystemService(Context.TELECOM_SERVICE) as TelecomManager
            val account = PhoneAccount.builder(handle(context), "termulaa sessions")
                .setCapabilities(PhoneAccount.CAPABILITY_SELF_MANAGED)
                .setSupportedUriSchemes(listOf(SCHEME))
                .build()
            try {
                telecom.registerPhoneAccount(account)
            } catch (_: Exception) {
            }
        }

        const val SCHEME = "termulaa"
        const val EXTRA_SENDER = "sender"

        fun address(sender: String): Uri = Uri.fromParts(SCHEME, sender, null)

        fun extras(sender: String) = Bundle().apply { putString(EXTRA_SENDER, sender) }
    }
}
