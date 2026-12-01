package com.debkosh.termulaa.call

import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import com.debkosh.termulaa.AppGraph

/**
 * Keeps the app running, with the microphone, while a session call is up.
 * Android requires it for listening with the screen off.
 */
class CallService : Service() {

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val graph = AppGraph.get(this)
        val sender = graph.calls.state.value?.sender
        if (sender == null) {
            stopSelf()
            return START_NOT_STICKY
        }
        val n = CallNotifications(this).ongoing(sender)
        val types = if (Build.VERSION.SDK_INT >= 30) {
            ServiceInfo.FOREGROUND_SERVICE_TYPE_PHONE_CALL or ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE
        } else if (Build.VERSION.SDK_INT >= 29) {
            ServiceInfo.FOREGROUND_SERVICE_TYPE_PHONE_CALL
        } else 0
        try {
            ServiceCompat.startForeground(this, CallNotifications.ID_ONGOING, n, types)
        } catch (_: Exception) {
            // Without the microphone type (started from the background): the
            // call still runs while the call screen is open.
            try {
                ServiceCompat.startForeground(this, CallNotifications.ID_ONGOING, n,
                    if (Build.VERSION.SDK_INT >= 29) ServiceInfo.FOREGROUND_SERVICE_TYPE_PHONE_CALL else 0)
            } catch (_: Exception) {
                stopSelf()
            }
        }
        return START_NOT_STICKY
    }

    companion object {
        fun start(context: Context) {
            try {
                ContextCompat.startForegroundService(context, Intent(context, CallService::class.java))
            } catch (_: Exception) {
            }
        }

        fun stop(context: Context) {
            context.stopService(Intent(context, CallService::class.java))
        }
    }
}
