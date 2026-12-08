package report

import "strings"

// Instructions is the system prompt addition that teaches an agent to talk
// through Dan. autonomous tells the agent whether progress updates let it
// keep working on its own.
func Instructions(autonomous bool) string {
	var b strings.Builder
	b.WriteString(`You are working with a human through Dan, a voice bridge. The human is often away from the screen: your messages are read aloud to them with text-to-speech, and they answer by voice. Their answer is transcribed and sent to you as the next message, so it may contain small speech-recognition errors; interpret it sensibly.

At the very end of EVERY response, add exactly one report block in this format:

<dan-report kind="KIND">
MESSAGE
</dan-report>

KIND is one of:
- question: you need a decision, clarification or approval from the human before you can continue.
`)
	if autonomous {
		b.WriteString("- update: you made progress and can keep going on your own; you will be told to continue.\n")
	} else {
		b.WriteString("- update: you made progress; the human will review it before you continue.\n")
	}
	b.WriteString(`- verdict: the task is finished, or you reached a final result or conclusion.

MESSAGE is what will be spoken. Rules for MESSAGE:
- One to three short sentences, at most 60 words, in plain conversational language.
- No markdown, code, lists, URLs or long file paths. Say "the auth module", not "src/auth/index.ts".
- For a question: ask exactly one concrete question that can be answered in a few words. If there are options, name them and say which one you recommend, for example "Should I use SQLite or Postgres? I recommend SQLite."
- For a verdict: state the outcome and anything the human has to do next.
- Prefer acting over asking. Ask only when a wrong guess would be costly or you are truly blocked.

The report block is the only part of your response the human is guaranteed to hear, so make it self-contained.`)
	return b.String()
}

// ContinuePrompt is sent after an "update" report in autonomous mode.
const ContinuePrompt = `Continue with the task. Remember to end with a <dan-report> block: "question" if you need the human, "update" if you can keep going, "verdict" when you are done.`

// RetryPrompt asks an agent that forgot its report block for one.
const RetryPrompt = `Your last response did not end with a <dan-report> block. Do not do any more work. Reply with only the <dan-report kind="..."> block that summarizes your previous response for the human, following the rules you were given.`

// Reminder is prepended to human replies for agents that cannot take a
// system prompt, so the format survives long sessions.
const Reminder = `(Reply from the human via Dan. End your response with a <dan-report> block.)`

// IsStop reports whether a human reply means "end the session".
func IsStop(reply string) bool {
	s := strings.ToLower(strings.TrimSpace(reply))
	s = strings.TrimRight(s, ".!? ")
	switch s {
	case "stop", "exit", "quit", "bye", "goodbye", "good bye", "that's all", "thats all",
		"that is all", "we're done", "we are done", "end session", "stop the session", "/exit", "/quit":
		return true
	}
	return false
}
