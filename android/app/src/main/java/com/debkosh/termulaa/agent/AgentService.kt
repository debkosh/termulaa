package com.debkosh.termulaa.agent

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.wifi.WifiManager
import android.os.Build
import android.os.IBinder
import android.os.PowerManager
import android.os.SystemClock
import android.util.Log
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.Worker
import androidx.work.WorkerParameters
import com.debkosh.termulaa.MainActivity
import com.debkosh.termulaa.R
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import java.io.File
import java.util.concurrent.TimeUnit

/**
 * Keeps this phone reachable as a termulaa machine: runs the terminal server
 * and the tunnel agent, restarting either when it exits, and holds the CPU and
 * Wi-Fi awake meanwhile, as termux-wake-lock does. A `specialUse` foreground
 * service, so it may start at boot and is not cut off after 6 hours.
 * Restarted on boot, after an update, and by [AgentWorker] every 15 minutes.
 */
class AgentService : Service() {

    private lateinit var agent: Agent
    private var wake: PowerManager.WakeLock? = null
    private var wifi: WifiManager.WifiLock? = null
    @Volatile private var stopped = false
    private val runners = mutableListOf<Runner>()
    private var bridge: AppBridge? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        agent = Agent(this)
        channel(this)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_STOP) agent.enabled = false
        if (!agent.enabled || !agent.isPaired) {
            stopped = true
            stopSelf()
            return START_NOT_STICKY
        }
        try {
            ServiceCompat.startForeground(
                this, ID, notification(this, agent.label),
                if (Build.VERSION.SDK_INT >= 34) ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE else 0,
            )
        } catch (e: Exception) {
            Log.w(TAG, "cannot start in the foreground: ${e.message}")
            stopSelf()
            return START_NOT_STICKY
        }
        if (runners.isEmpty()) start()
        return START_STICKY
    }

    private fun start() {
        trimLog(agent.log)
        agent.writeProfile()
        holdLocks()
        bridge = runCatching { AppBridge(this, agent.bridge).apply { start() } }
            .onFailure { Log.w(TAG, "no app bridge: ${it.message}") }.getOrNull()
        runners += Runner("server", agent.serverCommand())
        runners += Runner("agent", agent.agentCommand())
        runners.forEach { it.start() }
        _state.value = "Running"
    }

    override fun onDestroy() {
        stopped = true
        runners.forEach { it.halt() }
        runners.clear()
        bridge?.halt()
        bridge = null
        wake?.takeIf { it.isHeld }?.release()
        wifi?.takeIf { it.isHeld }?.release()
        _state.value = "Off"
        // Killed while still wanted: the worker brings it back.
        if (agent.enabled) AgentWorker.schedule(this)
        super.onDestroy()
    }

    @Suppress("DEPRECATION") // HIGH_PERF still holds on Android 13 and older; 14+ relies on the battery exemption.
    private fun holdLocks() {
        if (wake == null) {
            wake = (getSystemService(POWER_SERVICE) as PowerManager)
                .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "termulaa:agent")
                .apply { setReferenceCounted(false); acquire() }
        }
        if (wifi == null) {
            wifi = (applicationContext.getSystemService(WIFI_SERVICE) as WifiManager)
                .createWifiLock(WifiManager.WIFI_MODE_FULL_HIGH_PERF, "termulaa:agent")
                .apply { setReferenceCounted(false); acquire() }
        }
    }

    /** Runs one command, again and again until the service stops, backing off when it dies young. */
    private inner class Runner(private val name: String, private val command: List<String>) : Thread("agent-$name") {
        @Volatile private var process: Process? = null

        override fun run() {
            var failures = 0
            while (!stopped) {
                val began = SystemClock.elapsedRealtime()
                val code = try {
                    val p = agent.process(command)
                        .redirectOutput(ProcessBuilder.Redirect.appendTo(agent.log))
                        .start()
                    process = p
                    p.waitFor()
                } catch (e: Exception) {
                    Log.w(TAG, "$name: ${e.message}")
                    -1
                }
                if (stopped) return
                failures = if (SystemClock.elapsedRealtime() - began > 60_000) 1 else failures + 1
                val wait = RETRY_SECONDS[minOf(failures, RETRY_SECONDS.size) - 1]
                Log.w(TAG, "$name exited ($code), restarting in ${wait}s")
                _state.value = "The $name stopped (exit $code); restarting in ${wait}s"
                try {
                    sleep(wait * 1000L)
                } catch (_: InterruptedException) {
                    return
                }
                if (!stopped) _state.value = "Running"
            }
        }

        fun halt() {
            process?.destroy()
            interrupt()
        }
    }

    companion object {
        private const val TAG = "termulaa.agent"
        private const val ACTION_STOP = "com.debkosh.termulaa.agent.STOP"
        private const val CHANNEL = "agent"
        private const val ID = 102
        private val RETRY_SECONDS = listOf(2, 5, 10, 30, 60, 120)
        private const val MAX_LOG = 512 * 1024L

        private val _state = MutableStateFlow("Off")
        val state: StateFlow<String> = _state

        fun start(context: Context) {
            try {
                ContextCompat.startForegroundService(context, Intent(context, AgentService::class.java))
            } catch (e: Exception) {
                Log.w(TAG, "cannot start: ${e.message}")
            }
        }

        fun stop(context: Context) {
            context.stopService(Intent(context, AgentService::class.java))
        }

        private fun trimLog(log: File) {
            if (log.length() > MAX_LOG) log.writeText(log.readLines().takeLast(200).joinToString("\n", postfix = "\n"))
        }

        private fun channel(context: Context) {
            (context.getSystemService(NOTIFICATION_SERVICE) as NotificationManager).createNotificationChannel(
                NotificationChannel(CHANNEL, "This phone as a machine", NotificationManager.IMPORTANCE_LOW)
                    .apply { description = "Shown while sessions can run commands on this phone" },
            )
        }

        private fun notification(context: Context, label: String): Notification {
            val open = PendingIntent.getActivity(
                context, 0,
                Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
            )
            val stop = PendingIntent.getService(
                context, 1,
                Intent(context, AgentService::class.java).setAction(ACTION_STOP),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
            )
            return NotificationCompat.Builder(context, CHANNEL)
                .setSmallIcon(R.drawable.ic_stat_termulaa)
                .setContentTitle("Reachable as $label")
                .setContentText("Sessions can run commands here · wake lock held")
                .setOngoing(true)
                .setSilent(true)
                .setContentIntent(open)
                .addAction(0, "Stop", stop)
                .build()
        }
    }
}

/** The safety net under [AgentService]: every 15 minutes, start it if it is wanted and gone. */
class AgentWorker(context: Context, params: WorkerParameters) : Worker(context, params) {
    override fun doWork(): Result {
        if (Agent(applicationContext).enabled) AgentService.start(applicationContext)
        return Result.success()
    }

    companion object {
        fun schedule(context: Context) {
            WorkManager.getInstance(context).enqueueUniquePeriodicWork(
                "agent-periodic", ExistingPeriodicWorkPolicy.KEEP,
                PeriodicWorkRequestBuilder<AgentWorker>(15, TimeUnit.MINUTES).build(),
            )
        }
    }
}

/** Brings the agent back after a reboot or an app update. */
class AgentBootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_BOOT_COMPLETED && intent.action != Intent.ACTION_MY_PACKAGE_REPLACED) return
        if (!Agent(context).enabled) return
        AgentService.start(context)
        AgentWorker.schedule(context)
    }
}
