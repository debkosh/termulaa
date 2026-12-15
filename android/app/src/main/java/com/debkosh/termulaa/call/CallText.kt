package com.debkosh.termulaa.call

/**
 * The lines a call types into a session (docs/call.md). They say all a session
 * needs to know, so it works for one whose instructions never mention calls.
 * [who] is the name the person's account has.
 */
object CallText {
    fun answered(who: String) = "[call] $who answered your notification by phone. $RULES"

    fun calling(who: String) = "[call] $who is calling you by phone. Tell them where things stand. $RULES"

    fun ended(who: String) = "[call ended] $who hung up and is not listening any more."

    private const val RULES = "They are listening, not looking. Until [call ended], answer only by running " +
        "termulaa notify info \"<a sentence or two>\" (or the notify command your own instructions name), which the " +
        "phone says in the call: plain spoken words, no code, paths or links. Run nothing yourself that takes " +
        "more than about a minute; hand it to a background agent and say so. Stay available. Their words " +
        "arrive starting with [voice] and may be misheard: ask when one makes no sense."
}
