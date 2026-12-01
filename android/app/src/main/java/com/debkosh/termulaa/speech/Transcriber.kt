package com.debkosh.termulaa.speech

/** Turns one utterance (16 kHz mono) into text; a failure's message is said to him. */
fun interface Transcriber {
    suspend fun transcribe(pcm: ShortArray): Result<String>
}
