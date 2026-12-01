package com.debkosh.termulaa.speech

import android.content.Context
import com.debkosh.termulaa.call.Replier
import com.debkosh.termulaa.push.PushStore

/** Builds the listening half of a call, or of the settings' test, for a [Recognition]. */
class Ears(
    private val context: Context,
    private val store: PushStore,
    val phoneWhisper: PhoneWhisper,
    private val replier: Replier,
) {
    val pauseMillis: Int get() = store.callPauseMillis

    /** What a call can use now, and the line to say when it is not the chosen one. */
    fun usable(): Pair<Recognition, String?> =
        Recognition.usable(store.recognition, phoneWhisper.ready, store.googleSpeechKey != null)

    /** The engine that transcribes a recording; null for Android's own (which records itself) or one not ready. */
    fun transcriber(r: Recognition, machine: String?): Transcriber? = when (r) {
        Recognition.ANDROID_ONLINE, Recognition.ANDROID_DEVICE -> null
        Recognition.WHISPER_PHONE -> phoneWhisper.takeIf { it.ready }
        Recognition.WHISPER_MAC -> machine?.let { m -> Transcriber { pcm -> replier.transcribe(m, Wav.encode(pcm)) } }
        Recognition.GOOGLE_CLOUD -> store.googleSpeechKey?.let { GoogleSpeech(it, store.vocabulary) }
    }

    /** [machine] is the session's, for Whisper on the Mac. */
    fun make(r: Recognition, machine: String?, host: EarHost): Ear {
        val pause = { store.callPauseMillis }
        val t = transcriber(r, machine)
        return if (t != null) RecordingEar(context, pause, t, host)
        else AndroidEar(context, onDevice = r == Recognition.ANDROID_DEVICE, pauseMillis = pause, host = host)
    }
}
