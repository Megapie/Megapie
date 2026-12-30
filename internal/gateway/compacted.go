package gateway

import (
	"hash/fnv"
	"io"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/codexsummary"
)

// compactedLeads open the user message an agent puts in place of the
// conversation it compacted, read from each one's release: Claude Code's
// (2.1.316) and Grok Build's (1.0.112), Grok Build's other, and Codex's
// (and magpie's, for a compaction it made for Codex: codexsummary).
var compactedLeads = []string{
	"This session is being continued from a previous conversation that ran out of context.",
	"Your conversation was summarized due to context constraints.",
	codexsummary.Prefix,
}

// summaryAt is the text of the last compaction's summary
// (compactedLeads) req holds, "" for none.
func summaryAt(req *Request) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		m := req.Messages[i]
		if m.Role != "user" {
			continue
		}
		for j := len(m.Parts) - 1; j >= 0; j-- {
			if p := m.Parts[j]; p.Kind == Text && slices.ContainsFunc(compactedLeads, func(lead string) bool { return strings.HasPrefix(strings.TrimSpace(p.Text), lead) }) {
				return p.Text
			}
		}
	}
	return ""
}

// summedOf is which compaction req goes on from: a digest of the opening
// of its last summary, never 0 or notSummed, and 0 for none.
func summedOf(req *Request) uint64 {
	text := summaryAt(req)
	if text == "" {
		return 0
	}
	h := fnv.New64a()
	text = strings.TrimSpace(text)
	io.WriteString(h, text[:min(len(text), summedMost)])
	return max(h.Sum64(), notSummed+1)
}

const (
	// notSummed is summedOf of a conversation answered with no summary in
	// it, where 0 is one not known (a stick kept before this was).
	notSummed = 1
	// summedMost is how much of a summary summedOf reads: an agent may put
	// more after it in the same text later on.
	summedMost = 8 << 10
)
