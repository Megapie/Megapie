package gateway

import (
	"context"
	"net/http"
)

// wholeReplyKey marks a request whose reply is wanted only whole: a
// compaction's summary (codexCompact), whose stream serve holds to its end
// (holdWriter.wantWhole).
type wholeReplyKey struct{}

func wantsWhole(ctx context.Context) bool {
	v, _ := ctx.Value(wholeReplyKey{}).(bool)
	return v
}

// compactionAskKey marks a request that is magpie's own summary ask for a
// compaction (codexCompact). It is not Codex's turn: a provider that
// isn't OpenAI's is given its developer messages as the system ones they
// are (forVendor), while Codex's own turns keep the role the client sent.
type compactionAskKey struct{}

func asksCompaction(ctx context.Context) bool {
	v, _ := ctx.Value(compactionAskKey{}).(bool)
	return v
}

// inCompaction is whether ctx is a summary ask for a compaction, its
// roles swapped or as sent (askAsSent).
func inCompaction(ctx context.Context) bool {
	_, ok := ctx.Value(compactionAskKey{}).(bool)
	return ok
}

func askCompaction(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), compactionAskKey{}, true))
}

func askWhole(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), wholeReplyKey{}, true))
}
