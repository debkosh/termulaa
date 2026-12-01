package com.debkosh.termulaa.speech

/** Who turns his voice into text in a call (docs/call.md, "Recognition"). */
enum class Recognition(val label: String, val about: String) {
    ANDROID_ONLINE("Android online", "Google's recognizer on the phone, online. Your voice goes to Google."),
    ANDROID_DEVICE("Android on device", "The phone's own offline recognizer. Nothing leaves the phone."),
    WHISPER_PHONE("Whisper on the phone", "Whisper base, run on the phone. Nothing leaves the phone."),
    WHISPER_MAC("Whisper on the Mac", "The session's machine transcribes with Whisper and your word list. Audio goes only to your machine."),
    GOOGLE_CLOUD("Google Cloud", "Google Cloud Speech-to-Text with your API key and the words below. Your voice goes to Google."),
    ;

    /** Records with the phone's microphone and cuts sentences itself, instead of Android's recognizer. */
    val records: Boolean get() = this == WHISPER_PHONE || this == WHISPER_MAC || this == GOOGLE_CLOUD

    companion object {
        /**
         * What a call can use now: [chosen], or Android online when it is not
         * ready, with the line that says so.
         */
        fun usable(chosen: Recognition, whisperOnPhone: Boolean, googleKey: Boolean): Pair<Recognition, String?> =
            when {
                chosen == WHISPER_PHONE && !whisperOnPhone ->
                    ANDROID_ONLINE to "Whisper is not on the phone yet, so Android online recognition is listening."
                chosen == GOOGLE_CLOUD && !googleKey ->
                    ANDROID_ONLINE to "There is no Google Cloud key, so Android online recognition is listening."
                else -> chosen to null
            }
    }
}

/** The words he uses that recognizers get wrong, for Google's phrase hints. */
object Vocabulary {
    val DEFAULT = listOf(
        "termulaa", "memd", "project-b", "orchestrator", "keykosh", "synckosh", "amarit",
        "Claude", "Claude Code", "session", "tmux", "notify", "Gradle", "MR", "branch", "commit", "release",
        "haan", "nahi", "theek hai", "accha", "kal subah", "abhi", "bas",
    )

    /** One word or phrase per line or comma. */
    fun parse(text: String): List<String> =
        text.split('\n', ',').map { it.trim() }.filter { it.isNotEmpty() }.distinct()
}
