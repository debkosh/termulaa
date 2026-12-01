package com.debkosh.termulaa.call

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.media.AudioAttributes
import android.media.RingtoneManager
import androidx.core.app.NotificationCompat
import androidx.core.app.Person
import androidx.core.graphics.drawable.IconCompat
import com.debkosh.termulaa.AppGraph
import com.debkosh.termulaa.R
import com.debkosh.termulaa.push.Avatar

/** The ringing call and the call in progress, as Android shows calls. */
class CallNotifications(private val context: Context) {

    private val nm = context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager

    init {
        nm.createNotificationChannel(
            NotificationChannel(CHANNEL_RING, "Incoming session calls", NotificationManager.IMPORTANCE_HIGH).apply {
                setSound(
                    RingtoneManager.getDefaultUri(RingtoneManager.TYPE_RINGTONE),
                    AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_NOTIFICATION_RINGTONE).build(),
                )
                enableVibration(true)
            },
        )
        nm.createNotificationChannel(
            NotificationChannel(CHANNEL_ONGOING, "Session call in progress", NotificationManager.IMPORTANCE_LOW),
        )
    }

    private fun person(sender: String) = Person.Builder()
        .setName(Avatar.name(sender))
        .setIcon(IconCompat.createWithBitmap(Avatar.bitmap(sender, 128)))
        .setImportant(true)
        .build()

    fun ringing(sender: String) {
        val screen = PendingIntent.getActivity(context, 1, Intent(context, CallActivity::class.java),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val answer = PendingIntent.getActivity(context, 2,
            Intent(context, CallActivity::class.java).setAction(CallActivity.ACTION_ANSWER),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val n = NotificationCompat.Builder(context, CHANNEL_RING)
            .setSmallIcon(R.drawable.ic_stat_termulaa)
            .setContentTitle(Avatar.name(sender))
            .setContentText(Avatar.project(sender).ifEmpty { "Session call" })
            .setStyle(NotificationCompat.CallStyle.forIncomingCall(person(sender), action(ACTION_DECLINE), answer))
            .setCategory(NotificationCompat.CATEGORY_CALL)
            .setPriority(NotificationCompat.PRIORITY_MAX)
            .setFullScreenIntent(screen, true)
            .setContentIntent(screen)
            .setOngoing(true)
            .build()
        n.flags = n.flags or Notification.FLAG_INSISTENT
        try {
            nm.notify(ID_RING, n)
        } catch (_: SecurityException) {
        }
    }

    fun stopRinging() = nm.cancel(ID_RING)

    fun ongoing(sender: String): Notification {
        val screen = PendingIntent.getActivity(context, 3, Intent(context, CallActivity::class.java),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        return NotificationCompat.Builder(context, CHANNEL_ONGOING)
            .setSmallIcon(R.drawable.ic_stat_termulaa)
            .setContentTitle(Avatar.name(sender))
            .setContentText("On a call")
            .setStyle(NotificationCompat.CallStyle.forOngoingCall(person(sender), action(ACTION_HANG_UP)))
            .setCategory(NotificationCompat.CATEGORY_CALL)
            .setContentIntent(screen)
            .setOngoing(true)
            .build()
    }

    private fun action(name: String): PendingIntent = PendingIntent.getBroadcast(
        context, name.hashCode(), Intent(context, CallActionReceiver::class.java).setAction(name),
        PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )

    companion object {
        const val CHANNEL_RING = "call_ring"
        const val CHANNEL_ONGOING = "call_ongoing"
        const val ID_RING = 7001
        const val ID_ONGOING = 7002
        const val ACTION_DECLINE = "com.debkosh.termulaa.call.DECLINE"
        const val ACTION_HANG_UP = "com.debkosh.termulaa.call.HANG_UP"
    }
}

/** Decline and hang up, from the call notifications. */
class CallActionReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val calls = AppGraph.get(context).calls
        when (intent.action) {
            CallNotifications.ACTION_DECLINE -> calls.decline()
            CallNotifications.ACTION_HANG_UP -> calls.hangUp()
        }
    }
}
