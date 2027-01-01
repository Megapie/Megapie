package gateway

// googleRan is which of Google's own tools a Gemini reply shows it ran.
// What they put into the prompt is counted apart from promptTokenCount, in
// toolUsePromptTokenCount, and charged as input like the rest of it: a page
// URL context read, what code printed, a file's passages. What Google Search
// and Maps found is not charged
// (https://aistudio.google.com/docs/pricing,
// https://cloud.google.com/vertex-ai/generative-ai/pricing), and the count
// doesn't say whose its tokens are.
type googleRan struct{ grounded, other bool }

// see reads a chunk of the reply, or all of it.
func (g *googleRan) see(chunk []byte) {
	g.grounded = g.grounded || bodyHas(chunk, `"groundingMetadata"`)
	g.other = g.other || bodyHas(chunk, `"urlContextMetadata"`) ||
		bodyHas(chunk, `"codeExecutionResult"`) || bodyHas(chunk, `"retrievedContext"`)
}

// input is how many of the n tokens the tools brought are input: all of
// them where a search ran beside another tool, for they can't be told apart.
func (g *googleRan) input(n int) int {
	if g.grounded && !g.other {
		return 0
	}
	return n
}
