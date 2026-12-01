# Voice calls with sessions: what the best stacks do, and what termulaa should do

Research for termulaa's session calls (`docs/call.md`, 0.9.x). Date: 2026-12-01.
Sources are cited inline by number; the list is at the end. Vendor numbers are
marked as vendor claims. The local benchmark in section 2 was run on this Mac
(Apple M3 Ultra) today.

---

## 0. The short answer

1. **The biggest single cause of bad transcripts is probably not the recognizer
   brand but the setup around it**: a short-query recognizer (Android
   SpeechRecognizer) that knows none of his words (termulaa, memd, session
   names, Hindi words), ends turns on a fixed silence, and very likely hears
   him through a Bluetooth call-mode microphone (8 or 16 kHz, compressed).
2. **Cheapest big win (no new vendor, no cost):** let the phone only *record*
   (with echo cancellation and an on-device voice activity detector), send the
   finished utterance as audio over the existing memd path to the Mac, and
   transcribe it there with Whisper large-v3-turbo on MLX, *prompted with his
   vocabulary*. On this Mac that takes about **0.23 s for a 7 s sentence**, and
   on my test the vocabulary prompt took word error from 6 % to 1 % and fixed
   every Hinglish word (section 2).
3. **Fix the cut-offs with a turn detector, not a longer pause.** A small
   open model (Pipecat Smart Turn v3, 8 MB, tens of ms) decides whether he has
   finished a thought; silence alone only caps it. Plus: words he adds after
   sending get merged into the same turn instead of becoming a new one.
4. **For natural conversation, the industry answer in late 2026 is a
   full-duplex voice "front desk" that delegates the thinking.** OpenAI shipped
   exactly this in September: GPT-Live-1 ($0.05 per minute) talks, backchannels
   and takes interruptions, and hands work to *your* backend through "client
   delegation" events; you speak the backend's answer back by appending it [1][2].
   That maps one to one onto "Claude Code session as the backend". Worth a
   spike after phase 1, not before.

---

## 1. Why the first calls went badly

| Symptom | Likely cause |
|---|---|
| "the lady brown song", garbled sentences | Google's online recognizer is tuned for short queries and dictation with a general language model; it has no idea of his jargon. Android's speech API gives no general phrase-hint list for the online service (biasing strings exist since API 33 but depend on the recognizer). |
| Also likely: **Bluetooth headset in call mode** | When a call is up, Android routes a Bluetooth mic over the hands-free profile: 8 kHz (CVSD) or at best 16 kHz wideband (mSBC), heavily compressed, plus the earbud's own noise suppression. Every recognizer degrades on this; some turn detectors are documented to break at 8 kHz [14]. Wired earphones or the phone mic give the recognizer far better audio. |
| Sentences cut off at pauses | Endpointing is silence-only. Google's recognizer also treats the silence-length extras as hints it often ignores (long-standing developer reports: it stops after 2 to 3 s regardless) [17]. Indian-English speakers often pause mid-thought ("so what I want is ... ki ..."). |
| Unnatural | Strict half duplex ("never both at once"): no barge-in, no backchannel ("mm", "okay"), and the gap between his last word and anything audible is pause (2.5 s) + recognizer final + relay + "Sent: ..." read-back + session thinking. Humans expect a response within about 200 to 500 ms, even if it is only "okay". |

---

## 2. Spike I ran: Whisper and Parakeet on this Mac

**Setup.** Four sentences in Indian English spoken by macOS `say -v Rishi`
(en_IN), two with Hinglish words ("Haan, theek hai ... kal subah", "what I
want is ki ..."), plus the same four mixed with pink noise (rough "outdoors").
16 kHz mono. Each transcribed after a warm-up; times are wall clock per
utterance. Script and audio: `spike/` next to this file.

| Model (runtime) | Time per ~7 s utterance | Real-time factor | WER clean | WER noisy |
|---|---|---|---|---|
| Whisper large-v3-turbo (mlx-whisper, GPU) | 0.22 to 0.25 s | 0.039 | 6 % | 3 % |
| **same, with a vocabulary prompt** | 0.22 to 0.25 s | 0.034 | **1 %** | **1 %** |
| distil-whisper large-v3 (mlx) | 0.21 s | 0.032 | 9 % | 7 % |
| Whisper small.en (mlx) | 0.16 s | 0.024 | 9 % | 10 % |
| Parakeet TDT 0.6b v3 (parakeet-mlx) | 0.12 s | 0.018 | 9 % | 9 % |
| Whisper large-v3-turbo (faster-whisper, CPU int8) | 4.3 s | 0.645 | 6 % | 3 % |

What the errors were:
- Without a prompt every model wrote "termular" or "terminal" for termulaa,
  "mem relay" or "memory lay" for memd, "Han, Thikhe ... Kulsaba" for "Haan,
  theek hai ... kal subah". Large-v3-turbo already got "theek hai" right.
- With the prompt (`Sudipta talks to Claude Code sessions about termulaa, memd,
  Gradle, MR, branch. Haan, theek hai, kal subah, accha.`) the only remaining
  error was "ki" heard as "key".
- Parakeet is the fastest and fine on plain English, but it cannot take a
  prompt and mangles the Hindi words; it is the wrong choice for him.
- faster-whisper runs on CPU on a Mac (no Metal), 20 times slower. Use MLX
  (or whisper.cpp with Metal/Core ML).

**Honest limits.** A synthetic voice is far cleaner and more regular than a
real person on a street with Bluetooth earbuds, and my prompt contained some
of the very words in the test, so the 1 % is optimistic. What it does show:
(a) speed is a non-issue on this Mac, a full sentence in a quarter second;
(b) Whisper large-v3-turbo handles Hinglish words in Latin script; (c) a
vocabulary prompt is the lever, and the Android recognizer does not have it.
In real use the prompt would be built per call: session name, repo, recent
words from the session's last message, and a fixed list of his Hindi fillers.

I also tried to time Kokoro TTS locally (mlx-audio), but its phonemizer
package shipped a broken espeak data path on this Python; not pursued.

---

## 3. Speech to text: the options

Prices are list prices for streaming unless noted. "Fit" means how it joins
termulaa: **Mac** (phone sends audio over memd to the Mac agent) or **direct**
(phone streams to the vendor; the key then lives on the phone, or a token is
minted by the Mac).

| Option | Indian English and Hinglish | Streaming and latency | Endpointing | Cost | Privacy | Fit |
|---|---|---|---|---|---|---|
| **Android SpeechRecognizer, online** (today) | Decent on plain en-IN; poor on jargon; Hindi words come out as English look-alikes. No custom vocabulary. | Streaming partials, fast | Silence only; silence extras often ignored [17] | Free | Audio to Google | In app already |
| **Android, on-device** | Worse (0.9.1 already found that) | Fast | Same | Free | Stays on phone | In app |
| **Google Cloud STT, Chirp 3** | en-IN is a GA language for Chirp 3, streaming supported [12]. Google's data on Indian accents is strong; supports phrase hints (adaptation). | Streaming | Silence-based plus voice activity events | Paid per minute; check current Chirp 3 rate [12] | Google Cloud | Direct or Mac |
| **OpenAI gpt-transcribe / gpt-live-transcribe / gpt-realtime-whisper** | Whisper family is good on Indian English; but in a code-switching study (Arabic, Persian, German pairs) gpt-4o-transcribe had 38.6 % mean WER versus 13.2 % for Scribe v2 [5]. Keyword hints and context supported on the live model [3]. | gpt-live-transcribe and gpt-realtime-whisper stream, "tunable latency" [3][4] | Server VAD in realtime sessions | **$0.017 per minute** ($1.02 per hour) for the realtime models [3][4]; older gpt-4o-transcribe family is due to retire 2027-02 | OpenAI | Direct or Mac |
| **Deepgram Nova-3 (`language=multi`)** | Hinglish supported with `multi`; keyterm prompting up to 100 terms [6]. Deepgram's own article says Hinglish WER across vendors ranges from 27 % to 70 % on identical audio [6]: Hinglish is hard for everyone. | Streaming, very fast | `speech_final` flags | about $0.46 per hour | Deepgram | Direct or Mac |
| **Deepgram Flux (multilingual)** | `flux-general-multi` covers 10 languages including **Hindi with mid-sentence code-switching** (April 2026) [7] | Streaming, built for agents | **Turn detection built into the model**, end-of-turn in under 400 ms, plus an "eager" early signal (vendor claim) [7]; LiveKit measured Flux at 12.9 % false cut-offs at a 300 ms budget [13] | $0.0077 per minute, about **$0.46 per hour** [8] | Deepgram | Direct or Mac |
| **AssemblyAI Universal-Streaming** | Multilingual streaming covers a handful of European languages; **no Hindi** in the streaming model per its launch post [9]. Universal-3 Pro was top on code-switching in the ServiceNow benchmark (European pairs) [5]. | Streaming | Semantic turn detection included | $0.15 per hour multilingual; $0.45 per hour for Universal-3.6 Pro realtime [9] | AssemblyAI | Direct or Mac |
| **ElevenLabs Scribe v3 Live** (Nov 2026) | 90+ languages, a multilingual mode for mid-sentence switches aimed at Hindi-English, Hindi errors down 36 % from v2 (vendor) [10]. Scribe v2 tied or led every pair in the independent code-switching benchmark [5]. | Median about 150 ms [10] | Voice activity based commit | about **$0.22 per hour** [10] | ElevenLabs | Direct or Mac |
| **Sarvam Saaras v3** (Indian vendor) | Built for Indian languages and code-mixed speech (Hinglish), streaming under 150 ms (vendor); about 19 % WER on IndicVoices [11] | Streaming | Voice activity based | Rs 30 to 90 per hour depending on channel [11] | Sarvam (India) | Direct or Mac |
| **Whisper large-v3-turbo on the Mac (MLX)** | Good on Indian English; Hindi words in Latin script; **prompt with his vocabulary** (section 2) | Not natively streaming; with voice-activity segmentation latency is turn end + about 0.25 s on this Mac | You supply it (section 4) | Free | Nothing leaves his machines | Mac |
| **Parakeet TDT v3 (MLX) / Vosk / sherpa-onnx on phone** | Fast but no prompting; weak on Hindi words (section 2). sherpa-onnx ships Android builds of streaming Zipformer and offline Parakeet with Silero VAD [15] | Streaming (Zipformer) or utterance | VAD | Free | On device | Phone or Mac |

**Reading of the evidence.** There is no independent Indian-English or
Hinglish leaderboard covering all of these; the guides say so plainly and
tell you to test on your own recordings [16]. The best independent signal on
code-switching (European pairs) puts ElevenLabs Scribe and AssemblyAI
Universal-3 Pro on top, Whisper-family and Deepgram Nova-3 behind [5]. For
Hindi specifically, Deepgram Flux multi, Scribe v3 Live and Sarvam are the
three that explicitly claim Hindi-English switching in streaming. So the
right move is a bake-off on *his* voice (spike A), with the free Mac Whisper
as the baseline to beat.

---

## 4. Turn-taking, endpointing, barge-in, echo

**Layers, from dumb to smart:**

1. **Voice activity detection (VAD).** Silero VAD is the de facto standard
   (tiny, runs on the phone or the Mac, about 1 ms per 30 ms frame). It tells
   speech from silence; it cannot tell "paused to think" from "done".
2. **Semantic or acoustic turn detectors.**
   - *Pipecat Smart Turn v3* (open, BSD-2): audio only, built on Whisper Tiny,
     about 8 MB int8, 12 ms on a modern CPU, 23 languages **including Hindi**
     [14]. It listens to intonation and rhythm of the last few seconds and
     says "complete" or "incomplete". Runs happily on the Mac.
   - *LiveKit turn detector*: text based (a 0.5 B Qwen model over the
     transcript), 14 languages, 50 to 160 ms claimed; LiveKit reports 9.9 %
     false cut-offs at a 300 ms budget against 12.9 % for Deepgram Flux [13].
     Needs a streaming transcript first.
   - *Built into the recognizer*: Deepgram Flux, AssemblyAI streaming, OpenAI
     `semantic_vad`. Simplest if you use that vendor.
3. **Policy on top.** The pattern that fixes "cut off at a pause" in real
   agents: short silence (about 0.5 to 0.8 s) **plus** turn detector says
   complete, then send; if the detector says incomplete, wait up to a long
   cap (3 to 4 s). And if he starts again within a second or two after
   sending, **merge** the new words into the same turn (for termulaa: hold the
   `[voice]` line for a short grace window, or send a follow-up the session is
   told to treat as a continuation).

**Open mic versus push to talk.** Open mic is right for earphones on the move;
keep it. Add the earphone button as an optional "I'm done" (a hard end of
turn) so he never has to wait out the pause.

**Barge-in.** Today the app never listens while speaking. To let him
interrupt: keep the mic open during TTS, run VAD (plus a minimum of about
300 ms of speech so a cough does not count), and stop TTS the moment he
speaks. This needs echo cancellation so the phone does not hear its own voice:
record with `MediaRecorder.AudioSource.VOICE_COMMUNICATION` in communication
mode, which enables the platform echo canceller and noise suppressor. With
earphones the echo path is small anyway. Full-duplex models (GPT-Live-1,
Gemini Live) do this inside the model and also tell a real interruption from
"mm-hm" [1][18].

**Backchannels and fillers.** Natural calls have the listener say "okay",
"mm" or "one sec, checking". A Claude Code session cannot do that in under
half a second; something local must (section 6).

---

## 5. Natural text to speech

| Option | Quality | Time to first audio | Cost | Notes |
|---|---|---|---|---|
| Android TTS (Google voices, en-IN) | Good, a bit flat | Instant, offline | Free | Fine as the app's own voice ("sent", "working") |
| **Google Chirp 3 HD** (en-IN and hi-IN voices) | Very natural; streaming | Low (no published figure) | $30 per million characters, **first million characters each month free** [19] | His usage is far under 1 M chars a month, so effectively free; Indian voices exist |
| ElevenLabs Flash v2.5 | Very natural, Hindi supported | about 185 ms median (Coval, Sept 2026) [20] | $0.04 per 1,000 characters [21] | Best measured latency among hosted voices |
| Cartesia Sonic 3.x | Very natural | 270 to 440 ms in independent runs; vendor claims far lower [20] | Credit bundles | |
| OpenAI gpt-4o-mini-tts | Good | slowest: about 2.6 s mean [20] | | Deprecated, removed 2027-01-06 [20]; speech now comes from the realtime and live models |
| Kokoro-82M on the Mac | Natural for its size; American and British voices, Hindi voices exist | Should be well under real time on M3 Ultra (I could not time it, section 2) | Free | Local, private |
| Piper on the Mac or phone | Robotic-ish | Instant | Free | Not worth it over Android TTS |

**Recommendation:** for the session's voice, Google Chirp 3 HD en-IN through
the Mac (free tier, streaming, Indian voice), or ElevenLabs Flash if he prefers
its sound. For the app's own short lines, keep Android TTS (instant, offline).
TTS is the smallest part of the "unnatural" feeling; latency and turn-taking
are the larger part.

---

## 6. End-to-end voice stacks and the "front desk" idea

| Stack | What it is | Fit for termulaa |
|---|---|---|
| **OpenAI GPT-Live-1** (Sept 2026) | Full-duplex voice model: listens while speaking, handles interruptions and acknowledgements, native turn detection; **delegates reasoning to a backend you choose**. $0.05 per minute for the voice layer, billed per second; backend separate [1]. Speak cut interruptions during thinking pauses by almost 80 % [1]. | **Closest match.** "Client delegation": the session emits `session.delegation.created` (metadata only); your app reads the transcript events, does the work, and sends `session.commentary.append` (spoken, paraphrased) or `session.thinking.append` (silent context), up to 500 tokens each, with an automatic acknowledgement delay you can set [2]. Map: delegation → Mac types `[voice] ...` into the tmux pane; session's `notify` reply → `commentary.append`. Caveats: it paraphrases what it speaks; a forum report says it can speak before delegating; delegation event carries no task text, so the Mac must keep the transcript [2]. |
| OpenAI Realtime (gpt-realtime-2.x) | Speech to speech with tools; turn-based with server or semantic VAD | Possible front desk via function calls; token billed and resends history each turn (gets pricier as a call goes on) [22] |
| **Gemini Live** (native audio) | Speech to speech, affective dialogue, "proactive audio" that ignores background talk and noise [18]; tool calls; Hindi and Indian English strong | Cheaper per minute (audio about $0.005 in and $0.018 out per minute by third-party reading, but history is billed each turn) [23]; front desk via a function tool. Model names churn (previews shut down Nov 2026) [23]. |
| **Pipecat** (open source, Python) | Pipeline framework: transport, VAD, Smart Turn, any STT, LLM, TTS; runs on the Mac | Best for a self-hosted front desk: Silero + Smart Turn + Whisper (Mac) or Flux + a fast small LLM + Chirp or Kokoro. Full control, no per-minute platform fee. |
| **LiveKit Agents** | Same idea plus a WebRTC media server and Android SDK; has a GPT-Live plugin [24] | Good if the phone should speak WebRTC; adds a server to run |
| Vapi, Retell | Hosted voice-agent platforms, telephony first | $0.08 to $0.30 per minute all-in [25]; built for phone numbers and customer calls, wrong shape for a private app. Skip. |

**Would a front desk make it feel natural?** Yes, for three reasons, if it is
kept honest:
- **It answers in half a second.** "Okay, passing that to the memd session"
  or "mm, go on" while Claude thinks. That alone removes most of the "dead
  line" feeling.
- **It handles the conversational mechanics** the session should not:
  barge-in, "sorry, say that again", reading back a garbled phrase *only when
  unsure* ("did you say Gradle cache?"), "still working, about a minute".
- **It can hold the line during long work** and relay progress the session
  sends.

Risks and rules: the front desk must **never answer for the session** (no
invented status, no promises); it only acknowledges, clarifies, relays and
reads out. Everything he says still goes to the session as text, so the
session's transcript remains the record. A cheaper intermediate that gets
most of the feel without a speech model: local scripted fillers from the app
("got it", "sending", a soft hold tone while working) plus barge-in.

---

## 7. Recommendation: a phased plan for this setup

**Phase 1: own the audio, transcribe on the Mac (days, free).**
- Phone: replace `SpeechRecognizer` with `AudioRecord`
  (`VOICE_COMMUNICATION` source, 16 kHz) + Silero VAD on device. Prefer the
  phone or a wired mic; log the route (Bluetooth HFP 8 kHz, mSBC 16 kHz,
  wired, phone) with every utterance so we know what we are fighting.
- Send each utterance (Opus, a few KB per second) over memd to the Mac agent;
  a new agent call `POST /api/transcribe` next to `/api/type`.
- Mac: a resident MLX Whisper large-v3-turbo (amarit unit), prompt built per
  call from session name, repo, words in the session's last message and his
  Hindi fillers. About 0.25 s per sentence on this Mac.
- Endpointing: short silence (0.6 to 0.8 s) + Smart Turn v3 on the Mac; long
  cap of 3 s; merge words that arrive within about 2 s after sending.
- Keep "Sent: ..." read-back but make it "only when unsure" (Whisper's
  per-segment confidence) to save seconds on every turn.
- Keeps the current design promise: audio never leaves his machines.

**Phase 2: barge-in and better voice (a week, near free).**
- Mic stays open while speaking; VAD stops TTS when he talks.
- Session voice: Chirp 3 HD en-IN (free tier) streamed from the Mac, or
  Kokoro locally. App voice stays Android TTS.
- Local backchannels: an immediate "okay" or soft tone on end of turn, a hold
  sound while the session works.

**Phase 3: the front desk (only if phase 1 and 2 still feel unnatural).**
- GPT-Live-1 with client delegation, bridged on the Mac: phone audio to the
  Mac (or WebRTC direct with a Mac-minted token), delegation → `[voice]` into
  the pane, `notify` reply → `commentary.append`. About $3 per hour of talk.
- Alternative to compare: Pipecat on the Mac with Flux or Mac Whisper + a
  small fast model as the desk + Chirp/Kokoro.

**If he prefers a cloud recognizer over the Mac in phase 1:** Deepgram Flux
multilingual (Hindi switching + built-in turn detection, about $0.46 per hour)
or ElevenLabs Scribe v3 Live (about $0.22 per hour). Both are cheap at his
volume; both send audio to a third party.

---

## 8. Spikes worth building

**Spike A: ASR bake-off on his real voice (half a day once recordings exist).**
Record 30 to 50 of his real utterances through the phone in call mode
(earbuds outdoors, earbuds indoors, phone mic), raw 16 kHz WAV plus the audio
route, and hand-correct the transcripts. Run: Android online (what the call
heard), Mac Whisper turbo with and without the vocabulary prompt, Deepgram
Flux multi, Scribe v3 Live, gpt-live-transcribe. **Measures:** WER overall and
on his jargon and Hindi words separately; Bluetooth versus wired versus phone
mic; latency from end of speech to final text. The harness from section 2 is
reusable (`spike/bench.py`).

**Spike B: endpointing replay (a day).** Using the same recordings plus a few
long "thinking" turns with mid-sentence pauses, replay them through
(1) fixed 1.5 / 2.5 / 4 s silence, (2) Silero + Smart Turn v3, (3) Flux's
end of turn. **Measures:** false cut-off rate (sentence split in two) and mean
time from his last word to "sent". The target is under 5 % cut-offs at under
1 s to send.

**Spike C: front desk with GPT-Live-1 client delegation (two days).** A Mac
bridge for one tmux session, driven from a browser or the phone. **Measures:**
time from his last word to first audible response, faithfulness (did the desk
ever invent an answer the session did not give), barge-in behaviour on
earbuds, and cost per call minute. Compare against phase 2's local fillers to
decide whether the desk is worth $3 an hour.

---

## Sources

1. OpenAI, Introducing GPT-Live-1 in the API (Sept 2026): https://openai.com/index/introducing-gpt-live-1-in-the-api/
2. OpenAI docs, Delegation and tools in GPT-Live: https://developers.openai.com/api/docs/guides/live-delegation ; Voice latency and cost: https://developers.openai.com/api/docs/guides/voice-latency-cost
3. OpenAI, GPT-Live-Transcribe model page: https://developers.openai.com/api/docs/models/gpt-live-transcribe
4. OpenAI, GPT-Realtime-Whisper model page: https://developers.openai.com/api/docs/models/gpt-realtime-whisper
5. ServiceNow AI, Benchmarking frontier ASR on code-switched speech (June 2026): https://huggingface.co/blog/ServiceNow-AI/code-switching ; Commercial ASR on code-switching (Arabic, Persian, German): https://arxiv.org/pdf/2605.19069
6. Deepgram, Hinglish voice AI speech recognition (May 2026): https://deepgram.com/learn/hinglish-voice-ai-speech-recognition
7. Deepgram, Flux multilingual (April 2026): https://deepgram.com/learn/introducing-flux-multilingual ; changelog https://developers.deepgram.com/changelog/2026/4/15 ; SiliconANGLE https://siliconangle.com/2026/04/29/deepgram-expands-flux-10-languages-mid-call-switching-voice-agents/ ; config https://developers.deepgram.com/docs/flux/configuration
8. Deepgram pricing: https://deepgram.com/pricing ; Cloudflare Flux listing https://developers.cloudflare.com/workers-ai/models/flux/
9. AssemblyAI pricing: https://www.assemblyai.com/pricing.md ; multilingual streaming launch https://assemblyai.com/blog/introducing-multilingual-universal-streaming
10. ElevenLabs Scribe v3 / v3 Live coverage (Nov 2026): https://letsdatascience.com/news/elevenlabs-launches-scribe-v3-and-v3-live-speech-to-text-mod-82ce234a ; https://www.datastudios.org/post/elevenlabs-scribe-v3-live-speech-to-text-27-percent-fewer-errors-0-20-per-hour ; product page https://elevenlabs.io/realtime-speech-to-text-api
11. Sarvam Saaras v3: https://sarvam.ai/blogs/asr ; https://www.sarvam.ai/speech-to-text ; AWS listing https://aws.amazon.com/marketplace/pp/prodview-6a2ei6d2iimli
12. Google Cloud, Chirp 3 model (en-IN GA, streaming): https://cloud.google.com/speech-to-text/v2/docs/chirp_3-model ; pricing https://cloud.google.com/speech-to-text/pricing
13. LiveKit turn detector docs and benchmark: https://docs.livekit.io/agents/logic/turns/turn-detector.md ; https://livekit.com/blog/improved-end-of-turn-model-cuts-voice-ai-interruptions-39
14. Pipecat Smart Turn: https://github.com/pipecat-ai/smart-turn ; Daily, Smart Turn v3 in 12 ms: https://www.daily.co/blog/announcing-smart-turn-v3-with-cpu-inference-in-just-12ms/ ; 8 kHz caveat https://docs.rs/crate/wavekat-turn/0.0.7/source/README.md
15. sherpa-onnx releases: https://github.com/k2-fsa/sherpa-onnx/releases
16. Smallest.ai, measuring STT accuracy for Indian English (Oct 2026): https://smallest.ai/blog/indian-english-speech-to-text-accuracy ; Coval benchmarks https://www.coval.dev/blog/best-speech-to-text-providers-in-2026-independent-benchmarks-and-how-to-choose
17. Android RecognizerIntent docs: https://developer.android.com/reference/android/speech/RecognizerIntent ; silence extra ignored: https://www.github.com/pbakondy/cordova-plugin-speechrecognition/issues/113
18. Google, Gemini Live API and proactive audio: https://docs.cloud.google.com/vertex-ai/generative-ai/docs/live-api ; https://cloud.google.com/vertex-ai/generative-ai/docs/live-api/proactive-audio
19. Google Text-to-Speech pricing (Chirp 3 HD): https://cloud.google.com/text-to-speech/pricing ; voices https://docs.cloud.google.com/text-to-speech/docs/chirp3-hd
20. TTS latency comparisons (Coval-based, Sept to Oct 2026): https://gradium.ai/content/tts-latency-benchmark-2026 ; https://async.com/blog/tts-latency-vs-quality-benchmark/ ; https://futureagi.com/blog/best-tts-providers-voice-agents-2026/
21. ElevenLabs API pricing: https://elevenlabs.io/pricing/api
22. OpenAI Realtime costs: https://developers.openai.com/api/docs/guides/realtime-costs ; https://www.forasoft.com/article/openai-realtime-api-pricing
23. Gemini Live pricing notes: https://ai.google.dev/gemini-api/docs/pricing ; https://www.cekura.ai/blogs/gemini-live-api-pricing
24. LiveKit GPT-Live plugin: https://docs.livekit.io/agents/models/realtime/plugins/gpt-live
25. Vapi and Retell pricing comparisons: https://dupple.com/learn/vapi-vs-retell-ai ; https://ainora.lt/blog/ai-voice-agent-cost-per-minute-2026
