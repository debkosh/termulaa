package com.debkosh.termulaa.data

import com.debkosh.termulaa.core.Times
import kotlinx.serialization.Serializable

/**
 * Pure diff/merge logic between the live machine list and the locally
 * remembered machine table. No Android types — everything here is
 * table-driven-testable on the JVM.
 *
 * Server truth: only currently-connected machines appear in /rc/api/agents;
 * a disconnected machine simply VANISHES. So "offline" is entirely a local
 * inference: remembered-as-online but now absent.
 */

/** Locally remembered machine, keyed by the 8-hex machine id. */
@Serializable
data class RememberedMachine(
    val id: String,
    val label: String = "",
    val wasOnline: Boolean = false,
    /** Epoch millis of the last poll that saw this machine online. */
    val lastSeenOnline: Long? = null,
    /** Epoch millis of the newest PTY output we ever observed. Null = none/unknown. */
    val lastKnownOutput: Long? = null,
    /** True when the machine doesn't report last_output (older termulaa). */
    val outputUnknown: Boolean = false,
    val notifyEnabled: Boolean = true,
)

/** Result of fetching <machine.url>api/tabs for one machine during a check. */
sealed class TabsOutcome {
    data class Got(val tabs: List<TabInfo>) : TabsOutcome()
    /** Fetch failed (network/http) — leave remembered output state untouched. */
    object Unavailable : TabsOutcome()
}

/**
 * Newest last_output across tabs (epoch millis), plus whether the field was
 * missing on every tab (older termulaa ⇒ activity unknown).
 * Returns (null, true) for "unknown", (null, false) for "never yet".
 */
fun latestOutput(tabs: List<TabInfo>): Pair<Long?, Boolean> {
    if (tabs.isEmpty()) return Pair(null, false)
    var sawField = false
    var latest: Long? = null
    for (t in tabs) {
        if (t.last_output != null) {
            sawField = true
            val inst = Times.parseOrNever(t.last_output)
            if (inst != null) {
                val ms = inst.toEpochMilli()
                if (latest == null || ms > latest) latest = ms
            }
        }
    }
    return if (!sawField) Pair(null, true) else Pair(latest, false)
}

data class UnseenEvent(
    val machineId: String,
    val label: String,
    val outputAt: Long,
)

data class OfflineEvent(
    val machineId: String,
    val label: String,
    val lastSeenOnline: Long?,
)

data class CheckInput(
    val remembered: List<RememberedMachine>,
    val connected: List<Machine>,
    /** Per online machine id; missing key = tabs were not fetched (e.g. muted). */
    val tabsById: Map<String, TabsOutcome>,
    /** Per machine id, epoch millis last time the user "saw" the machine. */
    val seenWatermarks: Map<String, Long>,
    /** Per machine id, epoch millis of the newest output already notified. */
    val lastNotified: Map<String, Long>,
    val nowMillis: Long,
)

data class CheckResult(
    val newRemembered: List<RememberedMachine>,
    val unseen: List<UnseenEvent>,
    val offline: List<OfflineEvent>,
    /** Full replacement map for the lastNotified store. */
    val newLastNotified: Map<String, Long>,
)

/**
 * One background/foreground check step. Deterministic; the caller supplies
 * everything (including now) and persists/notifies from the result.
 */
fun computeCheck(input: CheckInput): CheckResult {
    val liveById = input.connected.associateBy { it.id }
    val rememberedById = input.remembered.associateBy { it.id }
    val newRemembered = LinkedHashMap<String, RememberedMachine>()
    val unseen = ArrayList<UnseenEvent>()
    val offline = ArrayList<OfflineEvent>()
    val newLastNotified = HashMap(input.lastNotified)

    // Pass 1: every live machine → remembered (created or refreshed).
    for (machine in input.connected) {
        val prev = rememberedById[machine.id]
        var m = (prev ?: RememberedMachine(id = machine.id)).copy(
            label = machine.label,
            wasOnline = true,
            lastSeenOnline = input.nowMillis,
        )
        when (val outcome = input.tabsById[machine.id]) {
            is TabsOutcome.Got -> {
                val (latest, unknown) = latestOutput(outcome.tabs)
                m = m.copy(outputUnknown = unknown)
                if (!unknown && latest != null) {
                    // Never move lastKnownOutput backwards (termulaa restarts etc).
                    if (m.lastKnownOutput == null || latest > m.lastKnownOutput!!) {
                        m = m.copy(lastKnownOutput = latest)
                    }
                    val watermark = input.seenWatermarks[machine.id] ?: 0L
                    val already = input.lastNotified[machine.id] ?: 0L
                    if (m.notifyEnabled && latest > watermark && latest > already) {
                        unseen.add(UnseenEvent(machine.id, machine.label, latest))
                        newLastNotified[machine.id] = latest
                    }
                }
            }
            TabsOutcome.Unavailable, null -> Unit // leave output state as-is
        }
        newRemembered[machine.id] = m
    }

    // Pass 2: remembered machines that are now absent.
    for (m in input.remembered) {
        if (liveById.containsKey(m.id)) continue
        if (m.wasOnline) {
            // online → gone transition detected on THIS check.
            offline.add(OfflineEvent(m.id, m.label, m.lastSeenOnline))
            newRemembered[m.id] = m.copy(wasOnline = false)
        } else {
            newRemembered[m.id] = m // stays offline, no repeat event
        }
    }

    return CheckResult(newRemembered.values.toList(), unseen, offline, newLastNotified)
}

/** One machine on the Terminals tab. */
data class MachineRow(
    val id: String,
    val label: String,
    val online: Boolean,
    val machineUrl: String?,
    /** The terminals open on it; null when they could not be read. */
    val tabs: List<TabInfo>?,
    val lastOutput: Long?,
    val outputUnknown: Boolean,
    val unseen: Boolean,
    val offlineSince: Long?,
    val notifyEnabled: Boolean,
    /** It has a browser that its agents share (docs/browser.md). */
    val browser: Boolean = false,
    /** It is a Mac with Screen Sharing on (docs/screen.md). */
    val screen: Boolean = false,
)

/**
 * Merge for the UI list: online machines first (server order), then
 * remembered-but-gone machines (most recently seen first).
 */
fun mergeForUi(
    remembered: List<RememberedMachine>,
    connected: List<Machine>?,
    tabsById: Map<String, TabsOutcome>,
    seenWatermarks: Map<String, Long>,
): List<MachineRow> {
    val rememberedById = remembered.associateBy { it.id }
    val rows = ArrayList<MachineRow>()
    val liveIds = HashSet<String>()
    if (connected != null) {
        for (machine in connected) {
            liveIds.add(machine.id)
            val mem = rememberedById[machine.id]
            val tabs = (tabsById[machine.id] as? TabsOutcome.Got)?.tabs
            val (latest, unknownNow) = if (tabs != null) latestOutput(tabs) else Pair(null, false)
            val lastOutput = latest ?: mem?.lastKnownOutput
            val unknown = if (tabs != null) unknownNow else (mem?.outputUnknown ?: false)
            val watermark = seenWatermarks[machine.id] ?: 0L
            rows.add(
                MachineRow(
                    id = machine.id,
                    label = machine.label,
                    online = true,
                    machineUrl = machine.url,
                    tabs = tabs,
                    lastOutput = lastOutput,
                    outputUnknown = unknown,
                    unseen = !unknown && lastOutput != null && lastOutput > watermark,
                    offlineSince = null,
                    notifyEnabled = mem?.notifyEnabled ?: true,
                )
            )
        }
    }
    val gone = remembered.filter { it.id !in liveIds }
        .sortedByDescending { it.lastSeenOnline ?: 0L }
    for (m in gone) {
        val watermark = seenWatermarks[m.id] ?: 0L
        rows.add(
            MachineRow(
                id = m.id,
                label = m.label,
                online = false,
                machineUrl = null,
                tabs = null,
                lastOutput = m.lastKnownOutput,
                outputUnknown = m.outputUnknown,
                unseen = !m.outputUnknown && m.lastKnownOutput != null && m.lastKnownOutput > watermark,
                offlineSince = m.lastSeenOnline,
                notifyEnabled = m.notifyEnabled,
            )
        )
    }
    return rows
}
