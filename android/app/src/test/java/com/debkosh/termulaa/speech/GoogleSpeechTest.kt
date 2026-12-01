package com.debkosh.termulaa.speech

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import java.util.Base64

class GoogleSpeechTest {
    @Test
    fun `the request is en-IN with hi-IN, latest_short, the words as hints, and the audio as raw PCM`() {
        val json = Json.parseToJsonElement(GoogleSpeech.requestJson(shortArrayOf(1, 2), listOf("memd", "theek hai"))).jsonObject
        val config = json["config"]!!.jsonObject
        assertEquals("LINEAR16", config["encoding"]!!.jsonPrimitive.content)
        assertEquals(16000, config["sampleRateHertz"]!!.jsonPrimitive.int)
        assertEquals("en-IN", config["languageCode"]!!.jsonPrimitive.content)
        assertEquals("hi-IN", config["alternativeLanguageCodes"]!!.jsonArray[0].jsonPrimitive.content)
        assertEquals("latest_short", config["model"]!!.jsonPrimitive.content)
        val hints = config["speechContexts"]!!.jsonArray[0].jsonObject
        assertEquals(listOf("memd", "theek hai"), hints["phrases"]!!.jsonArray.map { it.jsonPrimitive.content })
        val audio = Base64.getDecoder().decode(json["audio"]!!.jsonObject["content"]!!.jsonPrimitive.content)
        assertEquals(listOf<Byte>(1, 0, 2, 0), audio.toList())
    }

    @Test
    fun `no words, no hints`() {
        val config = Json.parseToJsonElement(GoogleSpeech.requestJson(shortArrayOf(), emptyList())).jsonObject["config"]!!.jsonObject
        assertNull(config["speechContexts"])
    }

    @Test
    fun `the answer is the best alternative of each result, and an error says Google's message`() {
        val body = """{"results":[{"alternatives":[{"transcript":"haan theek hai","confidence":0.9},{"transcript":"han"}],"languageCode":"hi-in"},
            {"alternatives":[{"transcript":" ask memd "}]}],"totalBilledTime":"3s"}"""
        assertEquals("haan theek hai ask memd", GoogleSpeech.transcript(body))
        assertEquals("", GoogleSpeech.transcript("{}"))
        assertEquals("API key not valid.", GoogleSpeech.errorMessage("""{"error":{"code":400,"message":"API key not valid."}}"""))
        assertNull(GoogleSpeech.errorMessage("<html>"))
    }
}
