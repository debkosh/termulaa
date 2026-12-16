package com.debkosh.termulaa.push

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import java.io.File

/** One received notification, kept to read later on the main page. */
@Serializable
data class HistoryEntry(
    val id: String,
    val at: Long, // epoch seconds, from ntfy
    val level: String,
    val from: String = "",
    val title: String,
    val body: String = "",
    val link: String = "",
    /** The sender's replace/cancel key: one per session. */
    val key: String = "",
    /** Taken back by the sender (he answered at the computer). */
    val taken: Boolean = false,
    /** Where to answer it: the sender's machine and terminal (docs/call.md). */
    val machine: String = "",
    val pane: String = "",
    val reply: String = "",
    /** [MSG] from the session, [MINE] his answer, [CALL] a call in the log. */
    val kind: String = MSG,
) {
    /** Who it is from, as a conversation is named. */
    val sender: String get() = from.ifBlank { "termulaa" }

    val address: Address? get() = if (machine.isEmpty()) null else Address(machine, key, pane, reply)

    companion object {
        const val MSG = "msg"
        const val MINE = "mine"
        const val CALL = "call"
    }
}

/** One sender's messages, newest first. */
data class Conversation(val sender: String, val entries: List<HistoryEntry>) {
    val latest: HistoryEntry get() = entries.first()
    /** Where an answer goes, from its newest message that says; null when none does. */
    val address: Address? get() = entries.firstNotNullOfOrNull { it.address }
}

/**
 * Who to answer: the agent [id] on [machine] (its label on the server), the
 * terminal it runs in, "" without one, and how it wants the answer, "" when it
 * did not say.
 */
data class Address(val machine: String, val id: String, val pane: String, val reply: String = "") {
    /** An agent may notify under another name than before; where it runs does not change. */
    fun same(other: Address): Boolean =
        machine == other.machine && (id.isNotEmpty() && id == other.id || pane.isNotEmpty() && pane == other.pane)
}

/**
 * The last [MAX] notifications, newest first, in a file in the app's
 * no-backup directory. It holds what was decrypted, so it never leaves the
 * phone.
 */
class History(private val file: File) {

    private val _entries = MutableStateFlow(load())
    val entries: StateFlow<List<HistoryEntry>> = _entries

    @Synchronized
    fun add(e: HistoryEntry) {
        if (_entries.value.any { it.id == e.id }) return
        save((listOf(e) + _entries.value).take(MAX))
    }

    /** Marks everything sent under [key] as taken back. */
    @Synchronized
    fun markTaken(key: String) {
        if (key.isEmpty() || _entries.value.none { it.key == key && !it.taken }) return
        save(_entries.value.map { if (it.key == key) it.copy(taken = true) else it })
    }

    /** A sender's messages still standing (not taken back), newest first. */
    fun recent(sender: String, limit: Int): List<HistoryEntry> =
        _entries.value.filter { it.sender == sender && !it.taken && it.kind == HistoryEntry.MSG }.take(limit)

    @Synchronized
    fun clear(sender: String) = save(_entries.value.filter { it.sender != sender })

    private fun save(list: List<HistoryEntry>) {
        _entries.value = list
        try {
            val tmp = File(file.path + ".tmp")
            tmp.writeText(Wire.json.encodeToString(ListSerializer(HistoryEntry.serializer()), list))
            tmp.renameTo(file)
        } catch (_: Exception) {
            // The list in memory still works; it just will not survive a restart.
        }
    }

    private fun load(): List<HistoryEntry> = try {
        if (file.exists()) Wire.json.decodeFromString(ListSerializer(HistoryEntry.serializer()), file.readText())
        else emptyList()
    } catch (_: Exception) {
        emptyList()
    }

    companion object {
        const val MAX = 200

        /** Entries grouped by sender, the conversation with the newest message first. */
        fun conversations(entries: List<HistoryEntry>): List<Conversation> =
            entries.groupBy { it.sender }.map { (s, es) -> Conversation(s, es) }
                .sortedByDescending { it.latest.at }
    }
}
