package com.debkosh.termulaa.speech

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runInterruptible
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.IOException
import java.util.Base64
import java.util.concurrent.TimeUnit

/**
 * Google Cloud Speech-to-Text, v1 speech:recognize: the one synchronous call
 * an API key may make, for utterances under a minute. Model latest_short
 * (short, directed speech), en-IN with hi-IN as the alternative, his words as
 * phrase hints. The key goes in a header, never in the URL or a log.
 */
class GoogleSpeech(
    private val key: String,
    private val phrases: List<String>,
    private val http: OkHttpClient = DEFAULT_HTTP,
) : Transcriber {

    override suspend fun transcribe(pcm: ShortArray): Result<String> = runInterruptible(Dispatchers.IO) {
        val request = Request.Builder().url(URL)
            .header("x-goog-api-key", key)
            .post(requestJson(pcm, phrases).toRequestBody(JSON))
            .build()
        try {
            http.newCall(request).execute().use { resp ->
                val body = resp.body?.string() ?: ""
                if (resp.isSuccessful) Result.success(transcript(body))
                else Result.failure(IOException("Google said ${errorMessage(body) ?: "HTTP ${resp.code}"}"))
            }
        } catch (e: IOException) {
            Result.failure(IOException("Google could not be reached"))
        }
    }

    companion object {
        const val URL = "https://speech.googleapis.com/v1/speech:recognize"
        const val MODEL = "latest_short"
        private val JSON = "application/json; charset=utf-8".toMediaType()
        private val DEFAULT_HTTP = OkHttpClient.Builder()
            .connectTimeout(10, TimeUnit.SECONDS).readTimeout(30, TimeUnit.SECONDS).build()

        fun requestJson(pcm: ShortArray, phrases: List<String>): String = buildJsonObject {
            put("config", buildJsonObject {
                put("encoding", "LINEAR16")
                put("sampleRateHertz", Wav.RATE)
                put("audioChannelCount", 1)
                put("languageCode", "en-IN")
                put("alternativeLanguageCodes", buildJsonArray { add(JsonPrimitive("hi-IN")) })
                put("model", MODEL)
                put("enableAutomaticPunctuation", true)
                if (phrases.isNotEmpty()) {
                    put("speechContexts", buildJsonArray {
                        add(buildJsonObject {
                            put("phrases", JsonArray(phrases.take(500).map { JsonPrimitive(it) }))
                            put("boost", 10)
                        })
                    })
                }
            })
            put("audio", buildJsonObject {
                put("content", Base64.getEncoder().encodeToString(Wav.pcmBytes(pcm)))
            })
        }.toString()

        /** The best transcript of each result, joined; empty when nothing was heard. */
        fun transcript(body: String): String {
            val results = Json.parseToJsonElement(body).jsonObject["results"]?.jsonArray ?: return ""
            return results.mapNotNull {
                it.jsonObject["alternatives"]?.jsonArray?.firstOrNull()?.jsonObject?.get("transcript")?.jsonPrimitive?.content?.trim()
            }.filter { it.isNotEmpty() }.joinToString(" ")
        }

        fun errorMessage(body: String): String? = try {
            Json.parseToJsonElement(body).jsonObject["error"]?.jsonObject?.get("message")?.jsonPrimitive?.content
        } catch (_: Exception) {
            null
        }
    }
}
